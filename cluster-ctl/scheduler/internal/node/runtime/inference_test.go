package runtime

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTransportTimeoutWithLiveContextKeeps504AndSuspends(t *testing.T) {
	executor := NewExecutor(time.Minute)
	executor.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		// A lower-level transport timeout while the caller context is alive.
		return nil, fmt.Errorf("transport exchange: %w", context.DeadlineExceeded)
	})
	instance := config.Instance{ID: "gpu-a", URL: "http://127.0.0.1:9/v1/chat/completions"}
	_, failed, demote := executor.Execute(context.Background(), "req-test", "public-model", instance, ChatRequest{
		Model:    "backend-model",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if failed == nil || failed.Status != http.StatusGatewayTimeout || failed.Kind != "backend_timeout" {
		t.Fatalf("execute() failure = %#v, want 504 backend_timeout", failed)
	}
	if !demote {
		t.Error("transport timeout with a live caller context did not decide demotion")
	}
}

func TestBackendRequestHasNoReplayHook(t *testing.T) {
	executor := NewExecutor(time.Second)
	var captured *http.Request
	executor.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		captured = r
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)),
		}, nil
	})
	instance := config.Instance{ID: "gpu-a", URL: "http://127.0.0.1:9/v1/chat/completions"}
	_, failed, demote := executor.Execute(context.Background(), "req-test", "public-model", instance, ChatRequest{
		Model:    "backend-model",
		Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	if failed != nil {
		t.Fatalf("execute() failure = %#v", failed)
	}
	if demote {
		t.Error("successful execution decided demotion")
	}
	if captured == nil {
		t.Fatal("transport did not observe the backend request")
	}
	// The HTTP/2 transport replays a POST after GOAWAY/REFUSED_STREAM only via
	// GetBody; clearing it enforces at-most-one actual dispatch. The trade-off
	// is deliberate: the HTTP/1 stale reused-connection retry requires GetBody
	// and may now surface as 502 instead of a transparent retry.
	if captured.GetBody != nil {
		t.Error("backend request carries a GetBody replay hook")
	}
	if captured.Body == nil {
		t.Error("backend request lost its body")
	}
}
