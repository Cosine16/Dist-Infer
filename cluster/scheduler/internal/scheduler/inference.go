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
)

const maxBackendResponseBytes int64 = 4 << 20

// inferenceExecutor sends a request to the single configured inference backend.
type inferenceExecutor struct {
	backendURL string
	timeout    time.Duration
	client     *http.Client
}

func newInferenceExecutor(backendURL string, timeout time.Duration) *inferenceExecutor {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &inferenceExecutor{
		backendURL: backendURL,
		timeout:    timeout,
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
func (e *inferenceExecutor) execute(parent context.Context, requestID, publicModel string, request backendRequest) (chatCompletion, *failure) {
	ctx, cancel := context.WithTimeout(parent, e.timeout)
	defer cancel()

	payload, err := json.Marshal(request)
	if err != nil {
		return chatCompletion{}, &failure{http.StatusInternalServerError, "internal_error", "could not encode the backend request"}
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, e.backendURL, bytes.NewReader(payload))
	if err != nil {
		return chatCompletion{}, &failure{http.StatusInternalServerError, "internal_error", "could not create the backend request"}
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")

	response, err := e.client.Do(httpRequest)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return chatCompletion{}, backendTimeout()
		}
		return chatCompletion{}, &failure{http.StatusBadGateway, "backend_unavailable", "could not connect to the inference backend"}
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		if response.StatusCode >= 400 && response.StatusCode <= 599 {
			return chatCompletion{}, &failure{response.StatusCode, "backend_error", fmt.Sprintf("inference backend returned HTTP %d", response.StatusCode)}
		}
		return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "inference backend returned an unsupported redirect or status"}
	}

	// The extra byte distinguishes a response at the exact limit from overflow.
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBackendResponseBytes+1))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return chatCompletion{}, backendTimeout()
		}
		return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "could not read the inference backend response"}
	}
	if int64(len(data)) > maxBackendResponseBytes {
		return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "inference backend response exceeds the size limit"}
	}
	completion, err := decodeChatCompletion(data, publicModel, requestID)
	if err == nil {
		return completion, nil
	}
	return chatCompletion{}, &failure{http.StatusBadGateway, "backend_error", "inference backend returned an invalid chat completion"}
}

func backendTimeout() *failure {
	return &failure{http.StatusGatewayTimeout, "backend_timeout", "inference backend execution exceeded the configured timeout"}
}
