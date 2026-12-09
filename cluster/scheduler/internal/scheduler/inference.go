package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

const maxBackendResponseBytes int64 = 4 << 20

// errExecutionTimeout is the context cause attached when the executor's own
// configured timeout fires. It distinguishes that case from the caller's
// cancellation or deadline, which must not demote the instance.
var errExecutionTimeout = errors.New("scheduler: inference execution timeout")

// inferenceExecutor sends a request to one selected inference instance.
type inferenceExecutor struct {
	timeout time.Duration
	client  *http.Client
}

func newInferenceExecutor(timeout time.Duration) *inferenceExecutor {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &inferenceExecutor{
		timeout: timeout,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// execute applies parent cancellation and the configured deadline to connection
// and response-body reading. Redirects are not followed and failures are not
// retried: after an interrupted POST, another attempt could duplicate inference.
//
// The returned demote flag is the executor's failure decision: a connection
// failure or an executor-imposed timeout asks the caller to demote the
// instance until a later health check succeeds. The caller applies it under
// the dispatch lock when releasing the reservation. Caller cancellation or
// deadline keeps the established public response without demotion, and
// backend HTTP error statuses (4xx/5xx) never change availability.
func (e *inferenceExecutor) execute(parent context.Context, requestID, publicModel string, instance config.Instance, request backendRequest) (chatCompletion, *failure, bool) {
	ctx, cancel := context.WithTimeoutCause(parent, e.timeout, errExecutionTimeout)
	defer cancel()

	payload, err := json.Marshal(request)
	if err != nil {
		return chatCompletion{}, &failure{http.StatusInternalServerError, "internal_error", "could not encode the backend request"}, false
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, instance.URL, bytes.NewReader(payload))
	if err != nil {
		return chatCompletion{}, &failure{http.StatusInternalServerError, "internal_error", "could not create the backend request"}, false
	}
	// net/http populates GetBody for a bytes.Reader, and the HTTP/2 transport
	// would use it to replay this POST after a GOAWAY or REFUSED_STREAM.
	// Clearing the hook keeps dispatch at most once. A request the transport
	// never dispatched stays safe without the hook: HTTP/2 can still switch
	// to a fresh connection while the body is unread. The one HTTP/1 fallback
	// that replays a stale reused connection requires GetBody, so it may now
	// surface as a connection failure instead of a transparent retry. That
	// limit is deliberate; no extra transport machinery is added for it.
	httpRequest.GetBody = nil
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")

	response, err := e.client.Do(httpRequest)
	if err != nil {
		failed, demote := e.classifyTransportError(ctx, err)
		return chatCompletion{}, failed, demote
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		if response.StatusCode >= 400 && response.StatusCode <= 599 {
			return chatCompletion{}, &failure{response.StatusCode, "backend_error", fmt.Sprintf("inference backend returned HTTP %d", response.StatusCode)}, false
		}
		return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "inference backend returned an unsupported redirect or status"}, false
	}

	// The extra byte distinguishes a response at the exact limit from overflow.
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBackendResponseBytes+1))
	if err != nil {
		failed, demote := e.classifyReadError(ctx)
		return chatCompletion{}, failed, demote
	}
	if int64(len(data)) > maxBackendResponseBytes {
		return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "inference backend response exceeds the size limit"}, false
	}
	completion, err := decodeChatCompletion(data, publicModel, requestID)
	if err == nil {
		return completion, nil, false
	}
	return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "inference backend returned an invalid chat completion"}, false
}

// classifyTransportError maps a failed round trip to the established public
// responses and the demotion decision. The status rule predates health
// gating: any deadline-shaped failure is 504 backend_timeout, whether it came
// from the executor's own timeout, the caller's deadline (even one carrying a
// custom WithTimeoutCause cause), or a lower-level transport timeout. The
// context cause is used only to tell the executor's own timeout apart and to
// detect caller cancellation/deadline, which keeps the status but never
// demotes. Raw upstream errors and messages never leave the scheduler.
func (e *inferenceExecutor) classifyTransportError(ctx context.Context, err error) (*failure, bool) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errExecutionTimeout):
		return backendTimeout(), true
	case cause == nil && errors.Is(err, context.DeadlineExceeded):
		// A lower-level transport timeout with a live caller context: keep
		// the established 504 and demote like any failed exchange.
		return backendTimeout(), true
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return backendTimeout(), false
	case cause != nil:
		return &failure{http.StatusBadGateway, "backend_unavailable", "could not connect to the inference backend"}, false
	default:
		return &failure{http.StatusBadGateway, "backend_unavailable", "could not connect to the inference backend"}, true
	}
}

// classifyReadError maps a response-body read failure with the established
// rule: only the request context's own deadline makes it 504 backend_timeout
// without demotion. An executor timeout (including a stalled body) demotes
// the instance; an incomplete transport-level read is a connection failure
// and demotes as well, without exposing any response content.
func (e *inferenceExecutor) classifyReadError(ctx context.Context) (*failure, bool) {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errExecutionTimeout):
		return backendTimeout(), true
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return backendTimeout(), false
	case cause != nil:
		return &failure{http.StatusBadGateway, "backend_error", "could not read the inference backend response"}, false
	default:
		return &failure{http.StatusBadGateway, "backend_error", "could not read the inference backend response"}, true
	}
}

func backendTimeout() *failure {
	return &failure{http.StatusGatewayTimeout, "backend_timeout", "inference backend execution exceeded the configured timeout"}
}
