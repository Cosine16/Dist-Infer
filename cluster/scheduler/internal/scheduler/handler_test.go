package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

const (
	publicModel      = "cluster-alias"
	backendModel     = "C:/private/models/qwen.gguf"
	validRequestBody = `{"model":"cluster-alias","messages":[{"role":"user","content":"private prompt"}],"max_tokens":64,"temperature":0.25}`
)

func testConfig(backendURL string) config.Config {
	return config.Config{
		ListenAddress:       config.DefaultListenAddress,
		MaxRequestBodyBytes: config.DefaultMaxRequestBodyBytes,
		ExecutionTimeout:    config.Duration{Duration: time.Second},
		HealthCheckInterval: config.Duration{Duration: time.Second},
		HealthCheckTimeout:  config.Duration{Duration: time.Second},
		ShutdownTimeout:     config.Duration{Duration: 15 * time.Second},
		Monitor: config.MonitorConfig{
			InstanceID:      config.DefaultMonitorInstanceID,
			RefreshInterval: config.Duration{Duration: config.DefaultMonitorRefreshInterval},
		},
		Instances: []config.Instance{{ID: "default", URL: backendURL, HealthURL: backendURL + "/health"}},
		Models: withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "default", BackendModel: backendModel},
		}}}, config.DefaultQueueCapacity, 100*time.Millisecond),
	}
}

func newTestHandler(cfg config.Config, logs io.Writer) http.Handler {
	handler, checker := newHealthHandler(cfg, logs)
	// Programmatic regression fixtures arrange a successful health observation
	// through a health-only fake transport, so existing HTTP assertions (such
	// as backend call counts) observe chat dispatches only.
	checker.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		header := make(http.Header)
		header.Set("Content-Type", "application/json")
		return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
	})
	checker.checkAll(context.Background())
	return handler
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func performRequest(handler http.Handler, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func responseErrorType(t *testing.T, body []byte) string {
	t.Helper()
	var response errorResponse
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode error response: %v; body = %s", err, body)
	}
	return response.Error.Type
}

func TestChatCompletionMapsAliasAndSanitizesResponseAndLogs(t *testing.T) {
	received := make(chan []byte, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- body
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"backend-internal-id","object":"chat.completion","created":123,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"public answer"},"finish_reason":"stop","logprobs":null}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5},"internal_path":%q}`, backendModel, backendModel)
	}))
	defer backend.Close()

	var logs bytes.Buffer
	handler := newTestHandler(testConfig(backend.URL), &logs)
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}

	var request backendRequest
	if err := json.Unmarshal(<-received, &request); err != nil {
		t.Fatalf("decode backend request: %v", err)
	}
	if request.Model != backendModel {
		t.Errorf("backend model = %q, want %q", request.Model, backendModel)
	}
	if len(request.Messages) != 1 || request.Messages[0].Content != "private prompt" {
		t.Errorf("backend messages = %#v", request.Messages)
	}
	if request.MaxTokens == nil || *request.MaxTokens != 64 || request.Temperature == nil || *request.Temperature != 0.25 {
		t.Errorf("backend parameters = max_tokens %v, temperature %v", request.MaxTokens, request.Temperature)
	}

	var completion chatCompletion
	if err := json.Unmarshal(response.Body.Bytes(), &completion); err != nil {
		t.Fatalf("decode completion: %v", err)
	}
	if completion.Model != publicModel || completion.ID == "backend-internal-id" || completion.ID == "" {
		t.Errorf("public response identity = model %q, id %q", completion.Model, completion.ID)
	}
	if len(completion.Choices) != 1 || completion.Choices[0].Message.Content != "public answer" || completion.Usage == nil || completion.Usage.TotalTokens != 5 {
		t.Errorf("completion = %#v", completion)
	}
	for _, forbidden := range []string{backendModel, "backend-internal-id", "internal_path"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("response contains forbidden backend data %q: %s", forbidden, response.Body.String())
		}
	}
	logOutput := logs.String()
	for _, forbidden := range []string{"private prompt", "public answer", backendModel, backend.URL} {
		if strings.Contains(logOutput, forbidden) {
			t.Errorf("logs contain forbidden content %q: %s", forbidden, logOutput)
		}
	}
	for _, expected := range []string{`"request_id":`, `"model":"cluster-alias"`, `"status":200`, `"execution_ms":`} {
		if !strings.Contains(logOutput, expected) {
			t.Errorf("logs missing %s: %s", expected, logOutput)
		}
	}
}

func TestRejectsUnsupportedAndInvalidRequests(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer backend.Close()
	handler := newTestHandler(testConfig(backend.URL), io.Discard)

	tests := []struct {
		name string
		body string
	}{
		{"streaming true", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"stream":true}`},
		{"streaming false", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"stream":false}`},
		{"tools", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"tools":[]}`},
		{"tool call", `{"model":"cluster-alias","messages":[{"role":"assistant","content":"hi","tool_calls":[]}]}`},
		{"multimodal", `{"model":"cluster-alias","messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`},
		{"unknown field", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"n":1}`},
		{"unsupported role", `{"model":"cluster-alias","messages":[{"role":"tool","content":"hi"}]}`},
		{"empty content", `{"model":"cluster-alias","messages":[{"role":"user","content":""}]}`},
		{"missing messages", `{"model":"cluster-alias"}`},
		{"zero max tokens", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"max_tokens":0}`},
		{"null max tokens", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"max_tokens":null}`},
		{"fractional max tokens", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"max_tokens":1.5}`},
		{"null temperature", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"temperature":null}`},
		{"excessive temperature", `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"temperature":2.1}`},
		{"malformed JSON", `{"model":`},
		{"empty body", ``},
		{"trailing JSON", validRequestBody + `{}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := performRequest(handler, test.body)
			if response.Code != http.StatusBadRequest {
				t.Errorf("status = %d, body = %s", response.Code, response.Body.String())
			}
			if kind := responseErrorType(t, response.Body.Bytes()); kind != "invalid_request_error" {
				t.Errorf("error type = %q", kind)
			}
		})
	}
	if calls.Load() != 0 {
		t.Errorf("backend calls = %d, want 0", calls.Load())
	}
}

func TestUnknownModelAndRouteErrors(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer backend.Close()
	handler := newTestHandler(testConfig(backend.URL), io.Discard)

	response := performRequest(handler, `{"model":"unknown","messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != http.StatusNotFound || responseErrorType(t, response.Body.Bytes()) != "model_not_found" {
		t.Errorf("unknown model response = %d %s", response.Code, response.Body.String())
	}

	request := httptest.NewRequest(http.MethodPost, "/v1/unknown", strings.NewReader(validRequestBody))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound || responseErrorType(t, recorder.Body.Bytes()) != "not_found" {
		t.Errorf("unknown endpoint response = %d %s", recorder.Code, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET response = %d, Allow = %q", recorder.Code, recorder.Header().Get("Allow"))
	}

	request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions?unsupported=true", strings.NewReader(validRequestBody))
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("query response = %d %s", recorder.Code, recorder.Body.String())
	}
	if calls.Load() != 0 {
		t.Errorf("backend calls = %d, want 0", calls.Load())
	}
}

func TestRequestBodyLimit(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer backend.Close()
	cfg := testConfig(backend.URL)
	cfg.MaxRequestBodyBytes = 128
	handler := newTestHandler(cfg, io.Discard)
	body := fmt.Sprintf(`{"model":"cluster-alias","messages":[{"role":"user","content":%q}]}`, strings.Repeat("x", 256))
	response := performRequest(handler, body)
	if response.Code != http.StatusBadRequest || responseErrorType(t, response.Body.Bytes()) != "invalid_request_error" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "size limit") || calls.Load() != 0 {
		t.Errorf("body = %s, backend calls = %d", response.Body.String(), calls.Load())
	}
}

func TestBackendHTTPErrorIsSanitizedAndNotRetried(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("status_%d", status), func(t *testing.T) {
			var calls atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				fmt.Fprintf(w, `{"error":{"message":"failed to load %s","type":"backend_secret"}}`, backendModel)
			}))
			defer backend.Close()

			var logs bytes.Buffer
			response := performRequest(newTestHandler(testConfig(backend.URL), &logs), validRequestBody)
			if response.Code != status {
				t.Errorf("status = %d, want %d", response.Code, status)
			}
			if kind := responseErrorType(t, response.Body.Bytes()); kind != "backend_error" {
				t.Errorf("error type = %q", kind)
			}
			if strings.Contains(response.Body.String(), backendModel) || strings.Contains(response.Body.String(), "backend_secret") {
				t.Errorf("response leaked backend error: %s", response.Body.String())
			}
			if strings.Contains(logs.String(), backendModel) || strings.Contains(logs.String(), "private prompt") {
				t.Errorf("logs leaked backend or prompt data: %s", logs.String())
			}
			if calls.Load() != 1 {
				t.Errorf("backend calls = %d, want exactly 1", calls.Load())
			}
		})
	}
}

func TestBackendTimeout(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(250 * time.Millisecond):
		}
	}))
	defer backend.Close()
	cfg := testConfig(backend.URL)
	cfg.ExecutionTimeout.Duration = 25 * time.Millisecond
	started := time.Now()
	response := performRequest(newTestHandler(cfg, io.Discard), validRequestBody)
	if response.Code != http.StatusGatewayTimeout || responseErrorType(t, response.Body.Bytes()) != "backend_timeout" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if elapsed := time.Since(started); elapsed > 200*time.Millisecond {
		t.Errorf("request took %v, want execution timeout to bound it", elapsed)
	}
	if calls.Load() != 1 {
		t.Errorf("backend calls = %d, want exactly 1", calls.Load())
	}
}

func TestBackendTimeoutWhileReadingResponseBody(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer backend.Close()

	cfg := testConfig(backend.URL)
	cfg.ExecutionTimeout.Duration = 25 * time.Millisecond
	response := performRequest(newTestHandler(cfg, io.Discard), validRequestBody)
	if response.Code != http.StatusGatewayTimeout || responseErrorType(t, response.Body.Bytes()) != "backend_timeout" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if calls.Load() != 1 {
		t.Errorf("backend calls = %d, want exactly 1", calls.Load())
	}
}

func TestBackendConnectionFailure(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	backendURL := backend.URL
	backend.Close()
	response := performRequest(newTestHandler(testConfig(backendURL), io.Discard), validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_unavailable" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), backendURL) {
		t.Errorf("response exposed backend URL: %s", response.Body.String())
	}
}

func TestInvalidBackendSuccessIsSafe(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"error":{"message":"failed to load %s"}}`, backendModel)
	}))
	defer backend.Close()
	response := performRequest(newTestHandler(testConfig(backend.URL), io.Discard), validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), backendModel) {
		t.Errorf("response leaked backend path: %s", response.Body.String())
	}
}

func TestBackendResponseSizeLimit(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		io.WriteString(w, strings.Repeat(" ", 4<<20))
	}))
	defer backend.Close()

	response := performRequest(newTestHandler(testConfig(backend.URL), io.Discard), validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "response exceeds the size limit") {
		t.Errorf("response does not describe the size limit: %s", response.Body.String())
	}
	if calls.Load() != 1 {
		t.Errorf("backend calls = %d, want exactly 1", calls.Load())
	}
}

func TestBackendRedirectIsNotFollowed(t *testing.T) {
	var redirectedCalls atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectedCalls.Add(1)
	}))
	defer destination.Close()
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer backend.Close()

	response := performRequest(newTestHandler(testConfig(backend.URL), io.Discard), validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if calls.Load() != 1 || redirectedCalls.Load() != 0 {
		t.Errorf("calls = %d, redirected calls = %d", calls.Load(), redirectedCalls.Load())
	}
	if strings.Contains(response.Body.String(), destination.URL) {
		t.Errorf("response exposed redirect target: %s", response.Body.String())
	}
}

func TestSupportedRolesAndParameterBoundaries(t *testing.T) {
	received := make(chan []byte, 3)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- body
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer backend.Close()
	handler := newTestHandler(testConfig(backend.URL), io.Discard)

	tests := []struct {
		name        string
		body        string
		wantMax     int
		wantTemp    float64
		wantTempSet bool
	}{
		{
			name: "all roles and omitted options",
			body: `{"model":"cluster-alias","messages":[{"role":"system","content":"rules"},{"role":"user","content":"question"},{"role":"assistant","content":"context"}]}`,
		},
		{
			name:        "minimum max tokens and temperature",
			body:        `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"max_tokens":1,"temperature":0}`,
			wantMax:     1,
			wantTempSet: true,
		},
		{
			name:        "maximum temperature",
			body:        `{"model":"cluster-alias","messages":[{"role":"user","content":"hi"}],"temperature":2}`,
			wantTemp:    2,
			wantTempSet: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := performRequest(handler, test.body)
			if response.Code != http.StatusOK {
				t.Fatalf("response = %d %s", response.Code, response.Body.String())
			}
			var request backendRequest
			if err := json.Unmarshal(<-received, &request); err != nil {
				t.Fatalf("decode backend request: %v", err)
			}
			if test.wantMax == 0 && request.MaxTokens != nil {
				t.Errorf("max_tokens = %v, want omitted", *request.MaxTokens)
			}
			if test.wantMax != 0 && (request.MaxTokens == nil || *request.MaxTokens != test.wantMax) {
				t.Errorf("max_tokens = %v, want %d", request.MaxTokens, test.wantMax)
			}
			if !test.wantTempSet && request.Temperature != nil {
				t.Errorf("temperature = %v, want omitted", *request.Temperature)
			}
			if test.wantTempSet && (request.Temperature == nil || *request.Temperature != test.wantTemp) {
				t.Errorf("temperature = %v, want %v", request.Temperature, test.wantTemp)
			}
		})
	}
}

func TestClientCancellationPropagatesToBackend(t *testing.T) {
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		started <- struct{}{}
		<-r.Context().Done()
		canceled <- struct{}{}
	}))
	defer backend.Close()
	defer backend.CloseClientConnections()

	handler := newTestHandler(testConfig(backend.URL), io.Discard)
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(validRequestBody))
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	request = request.WithContext(ctx)
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(response, request)
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("backend did not receive the request")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("backend request context was not canceled")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after cancellation")
	}

	if response.Code != http.StatusBadGateway {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if calls.Load() != 1 {
		t.Errorf("backend calls = %d, want exactly 1", calls.Load())
	}
}

func TestDisconnectedBackendIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack backend connection: %v", err)
			return
		}
		_ = connection.Close()
	}))
	defer backend.Close()
	response := performRequest(newTestHandler(testConfig(backend.URL), io.Discard), validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_unavailable" {
		t.Errorf("response = %d %s", response.Code, response.Body.String())
	}
	if calls.Load() != 1 {
		t.Errorf("backend calls = %d, want exactly 1", calls.Load())
	}
}
