package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

// healthBackend is a loopback test double whose health endpoint is controlled
// independently from its chat endpoint. The test goroutine swaps callbacks
// while server handlers run on their own goroutines with no other
// happens-before edge, so every mutable callback goes through a mutex-guarded
// setter; handlers copy the callback under the lock and invoke it after
// unlocking.
type healthBackend struct {
	server       *httptest.Server
	healthStatus atomic.Int32
	healthCalls  atomic.Int32
	chatCalls    atomic.Int32
	mu           sync.Mutex
	beforeHealth func()
	healthBody   func(w http.ResponseWriter, r *http.Request)
	chat         func(w http.ResponseWriter, r *http.Request)
}

func newHealthBackend(t *testing.T) *healthBackend {
	t.Helper()
	backend := &healthBackend{}
	backend.healthStatus.Store(http.StatusOK)
	backend.chat = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}
	backend.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drain the request body before invoking callbacks. An HTTP/1 handler
		// that never consumes the body cannot observe the client disconnect
		// through r.Context(), so tests blocking on cancellation would wedge
		// and httptest.Server.Close would hang waiting for this connection.
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/health" {
			backend.healthCalls.Add(1)
			if hook := backend.beforeHealthHook(); hook != nil {
				hook()
			}
			if body := backend.healthBodyHandler(); body != nil {
				body(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(int(backend.healthStatus.Load()))
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		backend.chatCalls.Add(1)
		backend.chatHandler()(w, r)
	}))
	t.Cleanup(backend.server.Close)
	return backend
}

func (b *healthBackend) setBeforeHealth(hook func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.beforeHealth = hook
}

func (b *healthBackend) setHealthBody(handler func(w http.ResponseWriter, r *http.Request)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.healthBody = handler
}

func (b *healthBackend) setChat(handler func(w http.ResponseWriter, r *http.Request)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.chat = handler
}

func (b *healthBackend) beforeHealthHook() func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.beforeHealth
}

func (b *healthBackend) healthBodyHandler() func(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.healthBody
}

func (b *healthBackend) chatHandler() func(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.chat
}

func (b *healthBackend) instance(id string) config.Instance {
	return config.Instance{ID: id, URL: b.server.URL, HealthURL: b.server.URL + "/health"}
}

// testGate is a cleanup-released block. Tests open it explicitly to arrange
// ordering; t.Cleanup opens it on every exit path, so a fake handler blocked
// on the gate can never hang httptest.Server.Close after a failure.
type testGate struct {
	once sync.Once
	ch   chan struct{}
}

func newTestGate(t *testing.T) *testGate {
	t.Helper()
	gate := &testGate{ch: make(chan struct{})}
	t.Cleanup(gate.open)
	return gate
}

func (g *testGate) open() {
	g.once.Do(func() { close(g.ch) })
}

func (g *testGate) wait() {
	<-g.ch
}

// checkAll runs one synchronous probe pass over every instance. It is the
// deterministic arrangement seam for tests; production probing uses Run.
func (c *HealthChecker) checkAll(ctx context.Context) {
	for _, instance := range c.state.instances {
		c.probe(ctx, instance)
	}
}

func (c *HealthChecker) available(instanceID string) bool {
	return c.state.available(instanceID)
}

func healthTestConfig(executionTimeout time.Duration, instances []config.Instance, models []config.Model) config.Config {
	return config.Config{
		ListenAddress:       config.DefaultListenAddress,
		MaxRequestBodyBytes: config.DefaultMaxRequestBodyBytes,
		ExecutionTimeout:    config.Duration{Duration: executionTimeout},
		HealthCheckInterval: config.Duration{Duration: 20 * time.Millisecond},
		HealthCheckTimeout:  config.Duration{Duration: time.Second},
		ShutdownTimeout:     config.Duration{Duration: 15 * time.Second},
		Monitor: config.MonitorConfig{
			InstanceID:      config.DefaultMonitorInstanceID,
			RefreshInterval: config.Duration{Duration: config.DefaultMonitorRefreshInterval},
		},
		Instances: instances,
		Models:    models,
	}
}

// withQueue sets explicit queue limits on every model of a directly
// constructed fixture, which bypasses config.Load defaults.
func withQueue(models []config.Model, capacity int, timeout time.Duration) []config.Model {
	for index := range models {
		models[index].QueueCapacity = capacity
		models[index].QueueTimeout = config.Duration{Duration: timeout}
	}
	return models
}

func singleModel(mappings ...config.ModelBackend) []config.Model {
	// A short queue timeout keeps no-slot scenarios fast: an undispatched
	// request now waits for capacity and expires with 503 queue_timeout.
	return withQueue([]config.Model{{ID: publicModel, Backends: mappings}}, config.DefaultQueueCapacity, 100*time.Millisecond)
}

// newDispatchHandler builds the handler, checker, and dispatch state without
// arranging any health observation: every instance starts unavailable.
func newDispatchHandler(cfg config.Config, logs io.Writer) (http.Handler, *HealthChecker, *DispatchState) {
	checker := NewHealthChecker(cfg)
	state := NewDispatchState(cfg, checker)
	return NewHandler(cfg, state, slog.New(slog.NewJSONHandler(logs, nil))), checker, state
}

// newHealthHandler builds the handler without arranging any health
// observation: every instance starts unavailable.
func newHealthHandler(cfg config.Config, logs io.Writer) (http.Handler, *HealthChecker) {
	handler, checker, _ := newDispatchHandler(cfg, logs)
	return handler, checker
}

func waitFor(t *testing.T, message string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within deadline: %s", message)
}

func TestDispatchRequiresHealthyInstance(t *testing.T) {
	backend := newHealthBackend(t)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	handler, checker := newHealthHandler(cfg, io.Discard)

	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusServiceUnavailable || responseErrorType(t, response.Body.Bytes()) != "queue_timeout" {
		t.Fatalf("unhealthy response = %d %s, want 503 queue_timeout", response.Code, response.Body.String())
	}
	if backend.chatCalls.Load() != 0 {
		t.Fatalf("chat calls = %d, want 0 before any successful health check", backend.chatCalls.Load())
	}

	checker.checkAll(context.Background())
	response = performRequest(handler, validRequestBody)
	if response.Code != http.StatusOK {
		t.Fatalf("healthy response = %d %s", response.Code, response.Body.String())
	}
	if backend.chatCalls.Load() != 1 {
		t.Errorf("chat calls = %d, want 1 after health recovery", backend.chatCalls.Load())
	}
}

func TestSelectsFirstConfiguredHealthyInstance(t *testing.T) {
	backendA := newHealthBackend(t)
	backendB := newHealthBackend(t)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backendA.instance("gpu-a"), backendB.instance("gpu-b")},
		singleModel(
			config.ModelBackend{InstanceID: "gpu-a", BackendModel: "model-a"},
			config.ModelBackend{InstanceID: "gpu-b", BackendModel: "model-b"},
		))
	handler, checker := newHealthHandler(cfg, io.Discard)

	// Only the second configured instance is healthy: selection skips gpu-a.
	backendA.healthStatus.Store(http.StatusServiceUnavailable)
	checker.checkAll(context.Background())
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusOK {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if backendA.chatCalls.Load() != 0 || backendB.chatCalls.Load() != 1 {
		t.Fatalf("chat calls = %d, %d, want dispatch to the first healthy instance gpu-b", backendA.chatCalls.Load(), backendB.chatCalls.Load())
	}

	// Once the earlier configured instance recovers, it wins selection again.
	backendA.healthStatus.Store(http.StatusOK)
	checker.checkAll(context.Background())
	response = performRequest(handler, validRequestBody)
	if response.Code != http.StatusOK {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if backendA.chatCalls.Load() != 1 || backendB.chatCalls.Load() != 1 {
		t.Errorf("chat calls = %d, %d, want dispatch to the first configured healthy instance gpu-a", backendA.chatCalls.Load(), backendB.chatCalls.Load())
	}
}

func TestUnavailableModelResponsesAreSanitized(t *testing.T) {
	backend := newHealthBackend(t)
	var logs strings.Builder
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	handler, _ := newHealthHandler(cfg, &logs)

	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	for _, forbidden := range []string{backend.server.URL, backendModel, "gpu-a", "/health"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("503 response contains %q: %s", forbidden, response.Body.String())
		}
	}
	if strings.Contains(logs.String(), "backend_instance") {
		t.Errorf("undispatched request logged a backend instance: %s", logs.String())
	}

	// An unknown public model stays 404 even while nothing is healthy.
	response = performRequest(handler, `{"model":"unknown","messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != http.StatusNotFound || responseErrorType(t, response.Body.Bytes()) != "model_not_found" {
		t.Errorf("unknown model response = %d %s", response.Code, response.Body.String())
	}
	if backend.chatCalls.Load() != 0 {
		t.Errorf("chat calls = %d, want 0", backend.chatCalls.Load())
	}
}

func TestHealthCheckRejectsBurpStyleHTMLSuccess(t *testing.T) {
	const privateBody = "burp-private-response"
	backend := newHealthBackend(t)
	backend.setHealthBody(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<html><body>"+privateBody+"</body></html>")
	})
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("local-llm")},
		singleModel(config.ModelBackend{InstanceID: "local-llm", BackendModel: backendModel}))
	var logs strings.Builder
	handler, checker := newHealthHandler(cfg, &logs)

	checker.checkAll(context.Background())
	if checker.available("local-llm") {
		t.Fatal("HTML endpoint reported available without a llama.cpp health identity")
	}

	statusRequest := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status", nil)
	statusResponse := httptest.NewRecorder()
	handler.ServeHTTP(statusResponse, statusRequest)
	var snapshot struct {
		BackendInstances []struct {
			Available bool `json:"available"`
		} `json:"backend_instances"`
	}
	if err := json.Unmarshal(statusResponse.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode monitor status: %v", err)
	}
	if len(snapshot.BackendInstances) != 1 || snapshot.BackendInstances[0].Available {
		t.Errorf("monitor backend_instances = %#v, want unavailable", snapshot.BackendInstances)
	}
	if strings.Contains(statusResponse.Body.String(), privateBody) || strings.Contains(logs.String(), privateBody) {
		t.Error("health response body escaped into the monitor snapshot or logs")
	}

	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusServiceUnavailable || responseErrorType(t, response.Body.Bytes()) != "queue_timeout" {
		t.Errorf("dispatch response = %d %s, want unavailable", response.Code, response.Body.String())
	}
	if backend.chatCalls.Load() != 0 {
		t.Errorf("chat calls = %d, want no dispatch to an HTML endpoint", backend.chatCalls.Load())
	}
}

func TestHealthCheckFailureAndRecoveryGatesDispatch(t *testing.T) {
	backend := newHealthBackend(t)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	handler, checker := newHealthHandler(cfg, io.Discard)

	checker.checkAll(context.Background())
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("healthy response = %d %s", response.Code, response.Body.String())
	}

	backend.healthStatus.Store(http.StatusInternalServerError)
	checker.checkAll(context.Background())
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("after failed check response = %d %s, want 503", response.Code, response.Body.String())
	}

	backend.healthStatus.Store(http.StatusOK)
	checker.checkAll(context.Background())
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("after recovery response = %d %s", response.Code, response.Body.String())
	}
	if backend.chatCalls.Load() != 2 {
		t.Errorf("chat calls = %d, want 2 (gated while unhealthy)", backend.chatCalls.Load())
	}
}

func TestRunPerformsPromptChecksAndStopsOnCancel(t *testing.T) {
	backend := newHealthBackend(t)
	arrived := make(chan struct{}, 1)
	backend.setBeforeHealth(func() {
		select {
		case arrived <- struct{}{}:
		default:
		}
	})
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	// A huge interval proves availability comes from the prompt first check.
	cfg.HealthCheckInterval.Duration = time.Hour
	handler, checker := newHealthHandler(cfg, io.Discard)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // failure paths must still stop Run before server cleanup
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(ctx)
	}()

	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		t.Fatal("first health check was not prompt")
	}
	waitFor(t, "instance available after prompt check", func() bool {
		response := performRequest(handler, validRequestBody)
		return response.Code == http.StatusOK
	})

	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}

func TestProbesRunIndependentlyPerInstance(t *testing.T) {
	backendA := newHealthBackend(t)
	backendB := newHealthBackend(t)
	release := newTestGate(t)
	backendA.setBeforeHealth(release.wait)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backendA.instance("gpu-a"), backendB.instance("gpu-b")},
		singleModel(
			config.ModelBackend{InstanceID: "gpu-a", BackendModel: "model-a"},
			config.ModelBackend{InstanceID: "gpu-b", BackendModel: "model-b"},
		))
	handler, checker := newHealthHandler(cfg, io.Discard)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(ctx)
	}()
	defer func() {
		release.open() // unblock the in-flight probe before waiting for Run
		cancel()
		<-done
	}()

	// The blocked probe for gpu-a must not delay gpu-b or HTTP dispatch.
	waitFor(t, "gpu-b available while gpu-a probe is blocked", func() bool {
		return checker.available("gpu-b")
	})
	if checker.available("gpu-a") {
		t.Error("gpu-a available while its health check is still blocked")
	}
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusOK {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if backendA.chatCalls.Load() != 0 || backendB.chatCalls.Load() != 1 {
		t.Errorf("chat calls = %d, %d, want dispatch to gpu-b", backendA.chatCalls.Load(), backendB.chatCalls.Load())
	}
}

func TestAtMostOneConcurrentProbePerInstance(t *testing.T) {
	backend := newHealthBackend(t)
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	backend.setBeforeHealth(func() {
		current := inFlight.Add(1)
		for {
			max := maxInFlight.Load()
			if current <= max || maxInFlight.CompareAndSwap(max, current) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		inFlight.Add(-1)
	})
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	cfg.HealthCheckInterval.Duration = 5 * time.Millisecond
	_, checker := newHealthHandler(cfg, io.Discard)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(ctx)
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done

	if maxInFlight.Load() != 1 {
		t.Errorf("max concurrent probes = %d, want exactly 1", maxInFlight.Load())
	}
	if backend.healthCalls.Load() == 0 {
		t.Error("no health checks ran")
	}
}

func TestHealthCheckRejectsInvalidReadyResponses(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
	}{
		{name: "empty 200", status: http.StatusOK, contentType: "application/json"},
		{name: "empty 204", status: http.StatusNoContent, contentType: "application/json"},
		{name: "invalid JSON", status: http.StatusOK, contentType: "application/json", body: `{"status":`},
		{name: "missing status", status: http.StatusOK, contentType: "application/json", body: `{"ready":true}`},
		{name: "loading model", status: http.StatusOK, contentType: "application/json", body: `{"status":"loading model"}`},
		{name: "non-string status", status: http.StatusOK, contentType: "application/json", body: `{"status":200}`},
		{name: "wrong-case status key", status: http.StatusOK, contentType: "application/json", body: `{"Status":"ok"}`},
		{name: "non-JSON media type", status: http.StatusOK, contentType: "text/plain", body: `{"status":"ok"}`},
		{name: "oversized response", status: http.StatusOK, contentType: "application/json", body: `{"status":"ok"}` + strings.Repeat(" ", 64<<10)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := newHealthBackend(t)
			backend.setHealthBody(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", test.contentType)
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			})
			cfg := healthTestConfig(time.Second,
				[]config.Instance{backend.instance("gpu-a")},
				singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
			_, checker := newHealthHandler(cfg, io.Discard)

			checker.checkAll(context.Background())
			if checker.available("gpu-a") {
				t.Error("invalid ready response reported the instance available")
			}
		})
	}
}

func TestHealthCheckAcceptsReadyJSONWithCharsetAndExtraFields(t *testing.T) {
	backend := newHealthBackend(t)
	backend.setHealthBody(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "\n {\"status\":\"ok\",\"detail\":\"ready\"} \n")
	})
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	handler, checker := newHealthHandler(cfg, io.Discard)

	checker.checkAll(context.Background())
	if !checker.available("gpu-a") {
		t.Fatal("valid llama.cpp ready response was rejected")
	}
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("dispatch after valid ready response = %d %s", response.Code, response.Body.String())
	}
}

func TestHealthObservationTimeoutIncludesResponseBody(t *testing.T) {
	backend := newHealthBackend(t)
	releaseBody := newTestGate(t)
	headersFlushed := make(chan struct{})
	backend.setHealthBody(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush() // push the 200 headers before the body stalls
		close(headersFlushed)
		releaseBody.wait()
	})
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	cfg.HealthCheckTimeout.Duration = 25 * time.Millisecond
	handler, checker := newHealthHandler(cfg, io.Discard)

	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		checker.checkAll(context.Background())
	}()
	select {
	case <-headersFlushed:
	case <-time.After(3 * time.Second):
		t.Fatal("health probe did not receive the flushed response headers")
	}
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("health probe remained blocked after the body timeout")
	}
	if checker.available("gpu-a") {
		t.Fatal("instance available after the health response body stalled")
	}
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("dispatch after body timeout = %d %s, want 503", response.Code, response.Body.String())
	}
}

func TestHealthCheckDoesNotFollowRedirects(t *testing.T) {
	var targetCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			http.Redirect(w, r, "/healthy", http.StatusFound)
		case "/healthy":
			targetCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(server.Close)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{{ID: "gpu-a", URL: server.URL, HealthURL: server.URL + "/health"}},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	_, checker := newHealthHandler(cfg, io.Discard)

	checker.checkAll(context.Background())
	if checker.available("gpu-a") {
		t.Error("redirecting health endpoint reported healthy")
	}
	if targetCalls.Load() != 0 {
		t.Errorf("redirect target calls = %d, want 0 (redirects are not followed)", targetCalls.Load())
	}
}

func TestProbeTimeoutMarksUnavailable(t *testing.T) {
	backend := newHealthBackend(t)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	cfg.HealthCheckTimeout.Duration = 25 * time.Millisecond
	handler, checker := newHealthHandler(cfg, io.Discard)

	checker.checkAll(context.Background())
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("arranged healthy dispatch = %d %s", response.Code, response.Body.String())
	}

	// The endpoint stalls before answering; the per-probe timeout expires and
	// the instance is demoted even though the polling lifecycle is alive.
	release := newTestGate(t)
	backend.setBeforeHealth(release.wait)
	checker.checkAll(context.Background())
	if checker.available("gpu-a") {
		t.Error("instance available after a stalled health check exceeded its timeout")
	}
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusServiceUnavailable {
		t.Errorf("dispatch after probe timeout = %d %s, want 503", response.Code, response.Body.String())
	}
}

func TestCanceledPollLifecycleKeepsAvailability(t *testing.T) {
	backend := newHealthBackend(t)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	cfg.HealthCheckInterval.Duration = time.Hour // only the prompt first check runs
	handler, checker := newHealthHandler(cfg, io.Discard)

	checker.checkAll(context.Background())
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("arranged healthy dispatch = %d %s", response.Code, response.Body.String())
	}

	// The periodic probe blocks before answering; canceling the poll
	// lifecycle aborts it, and the abort must not demote the instance.
	probeStarted := make(chan struct{})
	release := newTestGate(t)
	var startedOnce sync.Once
	backend.setBeforeHealth(func() {
		startedOnce.Do(func() { close(probeStarted) })
		release.wait()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		checker.Run(ctx)
	}()
	select {
	case <-probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("periodic health probe did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if !checker.available("gpu-a") {
		t.Error("canceled poll lifecycle demoted the instance")
	}
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("dispatch after poll shutdown = %d %s, want 200", response.Code, response.Body.String())
	}
}

func normalChat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
}

func hijackCloseChat(w http.ResponseWriter, r *http.Request) {
	connection, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	_ = connection.Close()
}

// demotionFixture wires one health-gated instance and returns everything
// needed to observe demotion and recovery through HTTP behavior.
func demotionFixture(t *testing.T, executionTimeout time.Duration) (http.Handler, *HealthChecker, *healthBackend) {
	t.Helper()
	backend := newHealthBackend(t)
	cfg := healthTestConfig(executionTimeout,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	handler, checker := newHealthHandler(cfg, io.Discard)
	checker.checkAll(context.Background())
	if response := performRequest(handler, validRequestBody); response.Code != http.StatusOK {
		t.Fatalf("arranged healthy dispatch = %d %s", response.Code, response.Body.String())
	}
	return handler, checker, backend
}

func assertSuspendedThenRecovers(t *testing.T, handler http.Handler, checker *HealthChecker, backend *healthBackend, wantStatus int, wantType string, response *httptest.ResponseRecorder) {
	t.Helper()
	if response.Code != wantStatus || responseErrorType(t, response.Body.Bytes()) != wantType {
		t.Fatalf("failure response = %d %s, want %d %s", response.Code, response.Body.String(), wantStatus, wantType)
	}
	gated := performRequest(handler, validRequestBody)
	if gated.Code != http.StatusServiceUnavailable || responseErrorType(t, gated.Body.Bytes()) != "queue_timeout" {
		t.Fatalf("after demotion = %d %s, want 503 queue_timeout", gated.Code, gated.Body.String())
	}
	backend.setChat(normalChat)
	checker.checkAll(context.Background())
	recovered := performRequest(handler, validRequestBody)
	if recovered.Code != http.StatusOK {
		t.Fatalf("after health recovery = %d %s, want 200", recovered.Code, recovered.Body.String())
	}
}

func TestConnectionFailureSuspendsInstanceUntilHealthRecovery(t *testing.T) {
	handler, checker, backend := demotionFixture(t, time.Second)
	backend.setChat(hijackCloseChat)
	assertSuspendedThenRecovers(t, handler, checker, backend,
		http.StatusBadGateway, "backend_unavailable", performRequest(handler, validRequestBody))
}

func TestExecutionTimeoutSuspendsInstance(t *testing.T) {
	handler, checker, backend := demotionFixture(t, 25*time.Millisecond)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	assertSuspendedThenRecovers(t, handler, checker, backend,
		http.StatusGatewayTimeout, "backend_timeout", performRequest(handler, validRequestBody))
}

func TestBodyReadTimeoutSuspendsInstance(t *testing.T) {
	handler, checker, backend := demotionFixture(t, 25*time.Millisecond)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	assertSuspendedThenRecovers(t, handler, checker, backend,
		http.StatusGatewayTimeout, "backend_timeout", performRequest(handler, validRequestBody))
}

func TestTruncatedBodySuspendsInstance(t *testing.T) {
	handler, _, backend := demotionFixture(t, time.Second)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "1000")
		io.WriteString(w, `{"choices":[`)
		w.(http.Flusher).Flush()
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_ = connection.Close()
	})
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Fatalf("truncated response = %d %s, want 502 backend_error", response.Code, response.Body.String())
	}
	gated := performRequest(handler, validRequestBody)
	if gated.Code != http.StatusServiceUnavailable {
		t.Fatalf("after truncation = %d %s, want 503 (incomplete read is a connection failure)", gated.Code, gated.Body.String())
	}
}

func TestClientErrorKeepsInstanceAvailable(t *testing.T) {
	handler, _, backend := demotionFixture(t, time.Second)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	})
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusBadRequest || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Fatalf("response = %d %s, want 400 backend_error", response.Code, response.Body.String())
	}
	backend.setChat(normalChat)
	recovered := performRequest(handler, validRequestBody)
	if recovered.Code != http.StatusOK {
		t.Fatalf("caller 4xx must not demote: next dispatch = %d %s", recovered.Code, recovered.Body.String())
	}
}

func TestServerErrorKeepsInstanceAvailable(t *testing.T) {
	handler, _, backend := demotionFixture(t, time.Second)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusInternalServerError || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Fatalf("response = %d %s, want 500 backend_error", response.Code, response.Body.String())
	}
	backend.setChat(normalChat)
	recovered := performRequest(handler, validRequestBody)
	if recovered.Code != http.StatusOK {
		t.Fatalf("backend 5xx is not a transport failure: next dispatch = %d %s", recovered.Code, recovered.Body.String())
	}
}

func TestRedirectKeepsInstanceAvailable(t *testing.T) {
	handler, _, backend := demotionFixture(t, time.Second)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/elsewhere", http.StatusFound)
	})
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_error" {
		t.Fatalf("response = %d %s, want 502 backend_error", response.Code, response.Body.String())
	}
	backend.setChat(normalChat)
	recovered := performRequest(handler, validRequestBody)
	if recovered.Code != http.StatusOK {
		t.Fatalf("redirect response must not demote: next dispatch = %d %s", recovered.Code, recovered.Body.String())
	}
}

func TestParentCancellationKeepsInstanceAvailable(t *testing.T) {
	started := make(chan struct{}, 1)
	handler, _, backend := demotionFixture(t, 5*time.Second)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		started <- struct{}{}
		<-r.Context().Done()
	})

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
	case <-time.After(3 * time.Second):
		t.Fatal("backend did not receive the request")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not return after cancellation")
	}
	if response.Code != http.StatusBadGateway {
		t.Fatalf("canceled response = %d %s, want the established 502", response.Code, response.Body.String())
	}

	backend.setChat(normalChat)
	recovered := performRequest(handler, validRequestBody)
	if recovered.Code != http.StatusOK {
		t.Fatalf("caller cancellation must not demote: next dispatch = %d %s", recovered.Code, recovered.Body.String())
	}
}

func TestParentDeadlineKeepsInstanceAvailable(t *testing.T) {
	errCallerDeadline := errors.New("caller imposed deadline")
	deadlines := []struct {
		name  string
		apply func(ctx context.Context) (context.Context, context.CancelFunc)
	}{
		{"plain deadline", func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 30*time.Millisecond)
		}},
		// A custom WithTimeoutCause cause must not change the established 504
		// or demote the instance: the cause only tells the executor's own
		// timeout apart from caller-imposed cancellation.
		{"custom timeout cause", func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeoutCause(ctx, 30*time.Millisecond, errCallerDeadline)
		}},
	}
	for _, deadline := range deadlines {
		t.Run(deadline.name, func(t *testing.T) {
			handler, _, backend := demotionFixture(t, 5*time.Second)
			backend.setChat(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			})

			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(validRequestBody))
			ctx, cancel := deadline.apply(request.Context())
			defer cancel()
			request = request.WithContext(ctx)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusGatewayTimeout || responseErrorType(t, response.Body.Bytes()) != "backend_timeout" {
				t.Fatalf("parent deadline response = %d %s, want the established 504 backend_timeout", response.Code, response.Body.String())
			}

			backend.setChat(normalChat)
			recovered := performRequest(handler, validRequestBody)
			if recovered.Code != http.StatusOK {
				t.Fatalf("caller deadline must not demote: next dispatch = %d %s", recovered.Code, recovered.Body.String())
			}
		})
	}
}

func TestTransportTimeoutWithLiveContextKeeps504AndSuspends(t *testing.T) {
	executor := newInferenceExecutor(time.Minute)
	executor.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		// A lower-level transport timeout while the caller context is alive.
		return nil, fmt.Errorf("transport exchange: %w", context.DeadlineExceeded)
	})
	instance := config.Instance{ID: "gpu-a", URL: "http://127.0.0.1:9/v1/chat/completions"}
	_, failed, demote := executor.execute(context.Background(), "req-test", publicModel, instance, backendRequest{
		Model:    backendModel,
		Messages: []chatMessage{{Role: "user", Content: "hi"}},
	})
	if failed == nil || failed.status != http.StatusGatewayTimeout || failed.kind != "backend_timeout" {
		t.Fatalf("execute() failure = %#v, want 504 backend_timeout", failed)
	}
	if !demote {
		t.Error("transport timeout with a live caller context did not decide demotion")
	}
}

func TestStaleProbeDoesNotOverrideExecutionFailure(t *testing.T) {
	handler, checker, backend := demotionFixture(t, time.Second)

	// A health probe starts while the instance is healthy, then blocks. The
	// gate is cleanup-released, so a failure before open() cannot hang
	// server cleanup on the blocked handler.
	probeStarted := make(chan struct{})
	releaseProbe := newTestGate(t)
	var startedOnce sync.Once
	backend.setBeforeHealth(func() {
		startedOnce.Do(func() { close(probeStarted) })
		releaseProbe.wait()
	})
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		checker.checkAll(context.Background())
	}()
	select {
	case <-probeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("health probe did not start")
	}

	// The in-flight execution fails while the older probe is still blocked.
	backend.setChat(hijackCloseChat)
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_unavailable" {
		t.Fatalf("response = %d %s, want 502 backend_unavailable", response.Code, response.Body.String())
	}

	// The stale successful probe completes after the failure; it must not
	// mark the instance healthy again.
	releaseProbe.open()
	select {
	case <-probeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("health probe did not finish")
	}
	gated := performRequest(handler, validRequestBody)
	if gated.Code != http.StatusServiceUnavailable {
		t.Fatalf("stale probe overwrote the execution failure: = %d %s, want 503", gated.Code, gated.Body.String())
	}

	// A check started after the failure restores availability.
	backend.setBeforeHealth(nil)
	backend.setChat(normalChat)
	checker.checkAll(context.Background())
	recovered := performRequest(handler, validRequestBody)
	if recovered.Code != http.StatusOK {
		t.Fatalf("post-failure health check did not restore dispatch: %d %s", recovered.Code, recovered.Body.String())
	}
}

func TestBackendRequestHasNoReplayHook(t *testing.T) {
	executor := newInferenceExecutor(time.Second)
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
	_, failed, demote := executor.execute(context.Background(), "req-test", publicModel, instance, backendRequest{
		Model:    backendModel,
		Messages: []chatMessage{{Role: "user", Content: "hi"}},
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
