package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/cluster/transport"
	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/node/runtime"
)

// testRuntime builds the same pieces main wires together: a dispatch state
// over a minimal directly constructed config, an application request context,
// and a stop/await health pair. The caller supplies the handler and owns the
// listener and server.
func testRuntime(t *testing.T) (config.Config, *scheduler.DispatchState, context.Context, context.CancelFunc) {
	t.Helper()
	cfg := config.Config{
		ListenAddress:       config.DefaultListenAddress,
		MaxRequestBodyBytes: config.DefaultMaxRequestBodyBytes,
		ExecutionTimeout:    config.Duration{Duration: time.Second},
		HealthCheckInterval: config.Duration{Duration: time.Hour},
		HealthCheckTimeout:  config.Duration{Duration: time.Second},
		ShutdownTimeout:     config.Duration{Duration: 15 * time.Second},
		Monitor: config.MonitorConfig{
			InstanceID:      config.DefaultMonitorInstanceID,
			RefreshInterval: config.Duration{Duration: config.DefaultMonitorRefreshInterval},
		},
		Instances: []config.Instance{{ID: "gpu-a", URL: "http://127.0.0.1:1/v1/chat/completions", HealthURL: "http://127.0.0.1:1/health"}},
		Models: []config.Model{{
			ID:            "alias",
			QueueCapacity: 4,
			QueueTimeout:  config.Duration{Duration: 100 * time.Millisecond},
			Backends:      []config.ModelBackend{{InstanceID: "gpu-a", BackendModel: "backend-name"}},
		}},
	}
	checker := scheduler.NewHealthChecker(cfg, runtime.NewHealthProbe(cfg.HealthCheckTimeout.Duration).Check)
	state := scheduler.NewDispatchState(cfg, checker)
	requestCtx, cancelRequests := context.WithCancel(context.Background())
	t.Cleanup(cancelRequests)
	return cfg, state, requestCtx, cancelRequests
}

// testHealthPair returns a stop function and a wait group the drain must
// cancel and await, mirroring main's polling goroutine.
func testHealthPair() (context.CancelFunc, *sync.WaitGroup) {
	healthCtx, stopHealth := context.WithCancel(context.Background())
	var healthWG sync.WaitGroup
	healthWG.Add(1)
	go func() {
		defer healthWG.Done()
		<-healthCtx.Done()
	}()
	return stopHealth, &healthWG
}

// serveLoopback starts a real HTTP server on a loopback port with the given
// handler and a BaseContext bound to requestCtx, like main.
func serveLoopback(t *testing.T, handler http.Handler, requestCtx context.Context) (*http.Server, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &http.Server{
		Handler:     handler,
		BaseContext: func(net.Listener) context.Context { return requestCtx },
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return server, "http://" + listener.Addr().String()
}

func TestDrainSchedulerWarmShutdown(t *testing.T) {
	cfg, state, requestCtx, cancelRequests := testRuntime(t)
	handler := transport.NewHandler(cfg, state, runtime.NewExecutor(cfg.ExecutionTimeout.Duration), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	server, address := serveLoopback(t, handler, requestCtx)
	stopHealth, healthWG := testHealthPair()
	signals := make(chan os.Signal, 1)

	if code := drainScheduler(server, state, cancelRequests, stopHealth, healthWG, 2*time.Second, signals); code != 0 {
		t.Fatalf("drainScheduler() = %d, want 0 (warm drain)", code)
	}
	response, err := http.Get(address + "/api/v1/monitor/status")
	if err == nil {
		response.Body.Close()
		t.Fatal("server still accepts connections after a warm drain")
	}
	// Admission stopped: a new chat request answers 503 scheduler_shutting_down.
	recorder := performPost(handler, `{"model":"alias","messages":[{"role":"user","content":"hi"}]}`)
	if recorder.Code != http.StatusServiceUnavailable || errorType(t, recorder.Body.Bytes()) != "scheduler_shutting_down" {
		t.Errorf("post-drain chat response = %d %s, want 503 scheduler_shutting_down", recorder.Code, recorder.Body.String())
	}
}

func TestDrainSchedulerDeadlineForcesClose(t *testing.T) {
	_, state, requestCtx, cancelRequests := testRuntime(t)

	entered := make(chan struct{})
	var once sync.Once
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		<-block // deliberately not context-aware: only a server close releases it
	})
	server, address := serveLoopback(t, handler, requestCtx)
	stopHealth, healthWG := testHealthPair()
	signals := make(chan os.Signal, 1)

	requestErr := make(chan error, 1)
	go func() {
		response, err := http.Post(address+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"alias"}`))
		if err == nil {
			response.Body.Close()
		}
		requestErr <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request did not reach the handler")
	}

	if code := drainScheduler(server, state, cancelRequests, stopHealth, healthWG, 100*time.Millisecond, signals); code != 1 {
		t.Fatalf("drainScheduler() = %d, want 1 (deadline hard stop)", code)
	}
	select {
	case err := <-requestErr:
		if err == nil {
			t.Error("blocked request survived the forced close")
		}
	case <-time.After(3 * time.Second):
		t.Error("blocked request was not released by the forced close")
	}
}

func TestDrainSchedulerSecondSignalForcesClose(t *testing.T) {
	_, state, requestCtx, cancelRequests := testRuntime(t)

	entered := make(chan struct{})
	var once sync.Once
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		<-block
	})
	server, address := serveLoopback(t, handler, requestCtx)
	stopHealth, healthWG := testHealthPair()
	signals := make(chan os.Signal, 1)

	requestErr := make(chan error, 1)
	go func() {
		response, err := http.Post(address+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"alias"}`))
		if err == nil {
			response.Body.Close()
		}
		requestErr <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request did not reach the handler")
	}

	drained := make(chan int, 1)
	go func() {
		drained <- drainScheduler(server, state, cancelRequests, stopHealth, healthWG, 30*time.Second, signals)
	}()
	signals <- os.Interrupt
	select {
	case code := <-drained:
		if code != 1 {
			t.Errorf("drainScheduler() = %d, want 1 (second-signal hard stop)", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second signal did not force the drain to finish")
	}
	select {
	case err := <-requestErr:
		if err == nil {
			t.Error("blocked request survived the forced close")
		}
	case <-time.After(3 * time.Second):
		t.Error("blocked request was not released by the forced close")
	}
}

func TestDrainSchedulerCancelsRequestContext(t *testing.T) {
	// The BaseContext binding means a hard stop cancels every request context
	// without per-request application bookkeeping.
	_, state, requestCtx, cancelRequests := testRuntime(t)

	canceled := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(entered) })
		go func() {
			<-r.Context().Done()
			close(canceled)
		}()
		<-r.Context().Done()
	})
	server, address := serveLoopback(t, handler, requestCtx)
	stopHealth, healthWG := testHealthPair()
	signals := make(chan os.Signal, 1)

	requestErr := make(chan error, 1)
	go func() {
		response, err := http.Post(address+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"alias"}`))
		if err == nil {
			response.Body.Close()
		}
		requestErr <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request did not reach the handler")
	}

	if code := drainScheduler(server, state, cancelRequests, stopHealth, healthWG, 100*time.Millisecond, signals); code != 1 {
		t.Fatalf("drainScheduler() = %d, want 1", code)
	}
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Error("request context was not canceled by the hard stop")
	}
	<-requestErr
}

// errorBody, performPost, and errorType assert through the public HTTP
// surface; the scheduler package's own test helpers are not importable from
// package main.
type errorBody struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func performPost(handler http.Handler, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func errorType(t *testing.T, data []byte) string {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("decode error response: %v; body = %s", err, data)
	}
	return body.Error.Type
}
