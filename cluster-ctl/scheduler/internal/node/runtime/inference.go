// Package runtime adapts already-running inference services.
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

const maxBackendResponseBytes int64 = 4 << 20

// errExecutionTimeout is the context cause attached when the executor's own
// configured timeout fires. It distinguishes that case from the caller's
// cancellation or deadline, which must not demote the instance.
var errExecutionTimeout = errors.New("scheduler: inference execution timeout")

// Executor sends a request to one selected inference instance.
type Executor struct {
	timeout time.Duration
	client  *http.Client
}

// NewExecutor creates a client that bounds the entire inference exchange by timeout.
func NewExecutor(timeout time.Duration) *Executor {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &Executor{
		timeout: timeout,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Execute applies parent cancellation and the configured deadline to connection
// and response-body reading. Redirects are not followed and failures are not
// retried: after an interrupted POST, another attempt could duplicate inference.
//
// The returned demote flag is the executor's failure decision: a connection
// failure or an executor-imposed timeout asks the caller to demote the
// instance until a later health check succeeds. The caller applies it under
// the dispatch lock when releasing the reservation. Caller cancellation or
// deadline keeps the established public response without demotion, and
// backend HTTP error statuses (4xx/5xx) never change availability.
func (e *Executor) Execute(parent context.Context, requestID, publicModel string, instance config.Instance, request ChatRequest) (ChatCompletion, *Failure, bool) {
	ctx, cancel := context.WithTimeoutCause(parent, e.timeout, errExecutionTimeout)
	defer cancel()

	payload, err := json.Marshal(request)
	if err != nil {
		return ChatCompletion{}, &Failure{Status: http.StatusInternalServerError, Kind: "internal_error", Message: "could not encode the backend request"}, false
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, instance.URL, bytes.NewReader(payload))
	if err != nil {
		return ChatCompletion{}, &Failure{Status: http.StatusInternalServerError, Kind: "internal_error", Message: "could not create the backend request"}, false
	}
	// net/http populates GetBody for a bytes.Reader, and the HTTP/2 transport
	// would use it to replay this POST after a GOAWAY or REFUSED_STREAM.
	// Clearing the hook keeps dispatch at most once. A request the transport
	// never dispatched stays safe without the hook: HTTP/2 can still switch
	// to a fresh connection while the body is unread. The one HTTP/1 fallback
	// that replays a stale reused connection requires GetBody, so it may now
	// surface as a connection Failure instead of a transparent retry. That
	// limit is deliberate; no extra transport machinery is added for it.
	httpRequest.GetBody = nil
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")

	response, err := e.client.Do(httpRequest)
	if err != nil {
		failed, demote := e.classifyTransportError(ctx, err)
		return ChatCompletion{}, failed, demote
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		if response.StatusCode >= 400 && response.StatusCode <= 599 {
			return ChatCompletion{}, &Failure{Status: response.StatusCode, Kind: "backend_error", Message: fmt.Sprintf("inference backend returned HTTP %d", response.StatusCode)}, false
		}
		return ChatCompletion{}, &Failure{Status: http.StatusBadGateway, Kind: "backend_error", Message: "inference backend returned an unsupported redirect or status"}, false
	}

	// The extra byte distinguishes a response at the exact limit from overflow.
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBackendResponseBytes+1))
	if err != nil {
		failed, demote := e.classifyReadError(ctx)
		return ChatCompletion{}, failed, demote
	}
	if int64(len(data)) > maxBackendResponseBytes {
		return ChatCompletion{}, &Failure{Status: http.StatusBadGateway, Kind: "backend_error", Message: "inference backend response exceeds the size limit"}, false
	}
	completion, err := decodeChatCompletion(data, publicModel, requestID)
	if err == nil {
		return completion, nil, false
	}
	return ChatCompletion{}, &Failure{Status: http.StatusBadGateway, Kind: "backend_error", Message: "inference backend returned an invalid chat completion"}, false
}

// classifyTransportError maps a failed round trip to the established public
// responses and the demotion decision. The status rule predates health
// gating: any deadline-shaped Failure is 504 backend_timeout, whether it came
// from the executor's own timeout, the caller's deadline (even one carrying a
// custom WithTimeoutCause cause), or a lower-level transport timeout. The
// context cause is used only to tell the executor's own timeout apart and to
// detect caller cancellation/deadline, which keeps the status but never
// demotes. Raw upstream errors and messages never leave the scheduler.
func (e *Executor) classifyTransportError(ctx context.Context, err error) (*Failure, bool) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errExecutionTimeout):
		return backendTimeout(), true
	case cause == nil && errors.Is(err, context.DeadlineExceeded):
		// A lower-level transport timeout with a live caller context: keep
		// the established 504 and demote like any failed exchange.
		return backendTimeout(), true
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		failure := backendTimeout()
		failure.Canceled = true
		return failure, false
	case cause != nil:
		return &Failure{Canceled: true, Status: http.StatusBadGateway, Kind: "backend_unavailable", Message: "could not connect to the inference backend"}, false
	default:
		return &Failure{Status: http.StatusBadGateway, Kind: "backend_unavailable", Message: "could not connect to the inference backend"}, true
	}
}

// classifyReadError maps a response-body read Failure with the established
// rule: only the request context's own deadline makes it 504 backend_timeout
// without demotion. An executor timeout (including a stalled body) demotes
// the instance; an incomplete transport-level read is a connection Failure
// and demotes as well, without exposing any response content.
func (e *Executor) classifyReadError(ctx context.Context) (*Failure, bool) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errExecutionTimeout):
		return backendTimeout(), true
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		failure := backendTimeout()
		failure.Canceled = true
		return failure, false
	case cause != nil:
		return &Failure{Canceled: true, Status: http.StatusBadGateway, Kind: "backend_error", Message: "could not read the inference backend response"}, false
	default:
		return &Failure{Status: http.StatusBadGateway, Kind: "backend_error", Message: "could not read the inference backend response"}, true
	}
}

func backendTimeout() *Failure {
	return &Failure{Status: http.StatusGatewayTimeout, Kind: "backend_timeout", Message: "inference backend execution exceeded the configured timeout"}
}

// ChatMessage is a role and text sent to or returned by an inference instance.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest is the supported request forwarded to one inference instance.
type ChatRequest struct {
	TopK          *int          `json:"top_k,omitempty"`
	TopP          *float64      `json:"top_p,omitempty"`
	MinP          *float64      `json:"min_p,omitempty"`
	RepeatPenalty *float64      `json:"repeat_penalty,omitempty"`
	Seed          *int          `json:"seed,omitempty"`
	Model         string        `json:"model"`
	Messages      []ChatMessage `json:"messages"`
	MaxTokens     *int          `json:"max_tokens,omitempty"`
	Temperature   *float64      `json:"temperature,omitempty"`
}

// ChatCompletion is a sanitized response safe to return to a cluster client.
type ChatCompletion struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []choice `json:"choices"`
	Usage   *usage   `json:"usage,omitempty"`
}

type choice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Failure describes a safe HTTP status, error type, and message for an exchange failure.
type Failure struct {
	// Canceled records caller cancellation at the point of failure classification.
	// A later disconnect must not overwrite a completed backend failure.
	Canceled bool
	Status   int
	Kind     string
	Message  string
}

// Outcome preserves the HTTP error kind while distinguishing caller cancellation
// in scheduler events and traces.
func (f *Failure) Outcome() string {
	if f.Canceled {
		return "canceled"
	}
	return f.Kind
}

func decodeChatCompletion(data []byte, model, requestID string) (ChatCompletion, error) {
	var backend ChatCompletion
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&backend); err != nil {
		return ChatCompletion{}, errors.New("invalid backend JSON response")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ChatCompletion{}, errors.New("backend response must contain one JSON object")
	}
	if len(backend.Choices) == 0 {
		return ChatCompletion{}, errors.New("backend response has no choices")
	}
	for _, item := range backend.Choices {
		if item.Message.Role != "assistant" {
			return ChatCompletion{}, errors.New("backend response contains a non-assistant choice")
		}
		switch item.FinishReason {
		case "stop", "length", "content_filter":
		default:
			return ChatCompletion{}, errors.New("backend response contains an unsupported finish reason")
		}
	}

	// Construct a new response rather than forwarding backend fields. In
	// particular, backend model names, IDs, and extension fields may contain
	// local paths and must not cross the scheduler boundary.
	created := backend.Created
	if created <= 0 {
		created = time.Now().Unix()
	}
	return ChatCompletion{
		ID:      "chatcmpl-" + requestID,
		Object:  "chat.completion",
		Created: created,
		Model:   model,
		Choices: backend.Choices,
		Usage:   backend.Usage,
	}, nil
}
