package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

// loadTestConfig drives configuration through config.Load so queue tests
// exercise the same validation and defaults production uses.
func loadTestConfig(t *testing.T, document string) config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scheduler.json")
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatalf("write test config: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return cfg
}

// singleSlotConfigJSON configures one instance whose single execution slot is
// the contended resource, with an explicit short queue timeout on the model.
// The queue timeout is a per-model setting: a top-level queue_timeout key is
// rejected by config.Load.
func singleSlotConfigJSON(backendURL, queueTimeout string) string {
	return `{
  "execution_timeout": "30s",
  "health_check_interval": "1h",
  "health_check_timeout": "1s",
  "backends": [{"id": "gpu-a", "url": "` + backendURL + `"}],
  "models": [{"id": "` + publicModel + `", "queue_timeout": ` + queueTimeout + `, "backends": [{"instance_id": "gpu-a", "backend_model": "` + backendModel + `"}]}]
}`
}

// queuedConfig builds a directly constructed fixture: instances and models
// with explicit short queue limits, bypassing config.Load defaults.
func queuedConfig(executionTimeout time.Duration, instances []config.Instance, models []config.Model) config.Config {
	return healthTestConfig(executionTimeout, instances, models)
}

// waitQueueDepth blocks until the public model's waiting queue holds exactly
// depth entries, reading them under the dispatch lock. It is purely a
// synchronization barrier: tests still assert only public handler responses
// and actual backend HTTP requests.
func waitQueueDepth(t *testing.T, state *scheduler.DispatchState, model string, depth int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("queue depth for %q = %d", model, depth), func() bool {
		return state.QueueDepth(model) == depth
	})
}

// startGatedRequest runs one chat request on its own goroutine and reports the
// recorded response. The caller bounds every wait on the returned channel.
func startGatedRequest(handler http.Handler, body string) chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- performRequest(handler, body)
	}()
	return done
}

// startCancellableRequest runs one chat request with a caller-controlled
// context on its own goroutine. The test cancels the context and awaits the
// recorded response on the returned channel, bounding every wait itself.
func startCancellableRequest(handler http.Handler, body string) (context.CancelFunc, chan *httptest.ResponseRecorder) {
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	ctx, cancel := context.WithCancel(request.Context())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request.WithContext(ctx))
		done <- recorder
	}()
	return cancel, done
}

// performMonitorStatus fetches the public monitor snapshot through the handler.
func performMonitorStatus(t *testing.T, handler http.Handler) monitorStatus {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("monitor status = %d %s, want 200", recorder.Code, recorder.Body.String())
	}
	var status monitorStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode monitor status: %v; body = %s", err, recorder.Body.String())
	}
	return status
}

// healthOnlyServer is a standalone health endpoint used by tests whose chat
// backend must inspect request bodies: unlike healthBackend it never drains
// the chat body, because it serves health checks on a separate origin.
func healthOnlyServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	}))
	t.Cleanup(server.Close)
	return server
}

// recordingBackend is a dedicated httptest chat backend that decodes each POST
// body and records the last message content as an arrival marker, in order.
// FIFO and round-robin assertions identify requests from these decoded
// markers; healthBackend cannot provide them because it drains bodies before
// invoking callbacks.
type recordingBackend struct {
	server *httptest.Server
	mu     sync.Mutex
	marks  []string
	block  func(marker string)
}

func newRecordingBackend(t *testing.T, block func(marker string)) *recordingBackend {
	t.Helper()
	backend := &recordingBackend{block: block}
	backend.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) == 0 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		marker := payload.Messages[len(payload.Messages)-1].Content
		// Consume anything the JSON decoder buffered beyond the value so a
		// gated handler still sees a fully drained connection.
		_, _ = io.Copy(io.Discard, r.Body)
		backend.mu.Lock()
		block := backend.block
		backend.mu.Unlock()
		if block != nil {
			block(marker)
		}
		backend.mu.Lock()
		backend.marks = append(backend.marks, marker)
		backend.mu.Unlock()
		normalChat(w, r)
	}))
	t.Cleanup(backend.server.Close)
	return backend
}

func (b *recordingBackend) setBlock(block func(marker string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.block = block
}

func (b *recordingBackend) markers() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.marks...)
}

func TestQueuedRequestExpiresWhileSingleSlotHeld(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	entered := make(chan struct{})
	release := newTestGate(t)
	var firstSlot atomic.Bool
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		// Gate only the first request: it is the unique marker that holds the
		// instance's single slot. The healthBackend wrapper has already drained
		// the request body, and normalChat answers without reading it.
		if firstSlot.CompareAndSwap(false, true) {
			close(entered)
			release.wait()
		}
		normalChat(w, r)
	})
	cfg := loadTestConfig(t, singleSlotConfigJSON(backend.server.URL, `"50ms"`))
	handler, checker := newHealthHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	first := startGatedRequest(handler, validRequestBody)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not reach the backend")
	}

	started := time.Now()
	response := performRequest(handler, validRequestBody)
	if response.Code != http.StatusServiceUnavailable || responseErrorType(t, response.Body.Bytes()) != "queue_timeout" {
		t.Errorf("queued response = %d %s, want 503 queue_timeout", response.Code, response.Body.String())
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("queued request took %v, want it bounded by the queue timeout", elapsed)
	}
	if backend.chatCalls.Load() != 1 {
		t.Errorf("chat calls = %d, want 1 (the queued request never dispatches)", backend.chatCalls.Load())
	}

	release.open()
	select {
	case recorded := <-first:
		if recorded.Code != http.StatusOK {
			t.Errorf("first response = %d %s, want 200", recorded.Code, recorded.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not finish after the gate opened")
	}
}

func TestFIFOOrderDispatchesQueuedRequestsInArrivalOrder(t *testing.T) {
	t.Parallel()
	entered := make(chan string, 8)
	holderRelease := newTestGate(t)
	// Defer the open before the fake server registers its cleanup, so a failed
	// assertion can never leave server cleanup waiting on the gated handler.
	defer holderRelease.open()
	var firstSlot atomic.Bool
	backend := newRecordingBackend(t, func(marker string) {
		// Gate only the holder request; the queued waiters pass straight to
		// the marker record below.
		if firstSlot.CompareAndSwap(false, true) {
			entered <- marker
			holderRelease.wait()
		}
	})
	health := healthOnlyServer(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{{ID: "gpu-a", URL: backend.server.URL, HealthURL: health.URL + "/health"}},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 8, 3*time.Second))
	handler, checker, state := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	holder := startGatedRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"holder"}],"max_tokens":8}`)
	select {
	case marker := <-entered:
		if marker != "holder" {
			t.Fatalf("first backend marker = %q, want holder", marker)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("holder did not reach the backend")
	}

	// Enqueue A, prove it occupies the queue, then enqueue B behind it.
	queuedA := startGatedRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"waiter-a"}],"max_tokens":8}`)
	waitQueueDepth(t, state, publicModel, 1)
	queuedB := startGatedRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"waiter-b"}],"max_tokens":8}`)
	waitQueueDepth(t, state, publicModel, 2)

	view := performMonitorStatus(t, handler)
	n := view.BackendInstances[0]
	if view.Waiting[publicModel] != 2 || n.Capacity != 1 || len(n.Jobs) != 1 || n.Jobs[0].Model != publicModel || n.Jobs[0].Started.IsZero() || len(n.Probes) != 1 || !n.Probes[0].OK {
		t.Fatalf("unexpected active snapshot: %+v", view)
	}
	// Releasing the holder must dispatch A strictly before B.
	holderRelease.open()
	if response := <-queuedA; response.Code != http.StatusOK {
		t.Fatalf("first waiter response = %d %s, want 200", response.Code, response.Body.String())
	}
	if response := <-queuedB; response.Code != http.StatusOK {
		t.Fatalf("second waiter response = %d %s, want 200", response.Code, response.Body.String())
	}
	if response := <-holder; response.Code != http.StatusOK {
		t.Errorf("holder response = %d %s, want 200", response.Code, response.Body.String())
	}
	done := performMonitorStatus(t, handler)
	if done.Waiting[publicModel] != 0 || len(done.BackendInstances[0].Jobs) != 0 || len(done.Events) != 4 || done.Events[1].Kind != "completed" || done.Events[1].ID != n.Jobs[0].ID {
		t.Fatalf("unexpected completed snapshot: %+v", done)
	}
	if got, want := backend.markers(), []string{"holder", "waiter-a", "waiter-b"}; !slices.Equal(got, want) {
		t.Errorf("backend arrival order = %v, want %v (FIFO)", got, want)
	}
}

func TestRoundRobinAlternatesAcrossHealthyInstances(t *testing.T) {
	t.Parallel()
	backendA := newRecordingBackend(t, nil)
	backendB := newRecordingBackend(t, nil)
	healthA := healthOnlyServer(t)
	healthB := healthOnlyServer(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{
			{ID: "gpu-a", URL: backendA.server.URL, HealthURL: healthA.URL + "/health"},
			{ID: "gpu-b", URL: backendB.server.URL, HealthURL: healthB.URL + "/health"},
		},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: "model-a"},
			{InstanceID: "gpu-b", BackendModel: "model-b"},
		}}}, 8, 3*time.Second))
	handler, checker, _ := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	// Four direct dispatches alternate instances in configured order.
	for index := 0; index < 4; index++ {
		body := fmt.Sprintf(`{"model":"cluster-alias","messages":[{"role":"user","content":"direct-%d"}],"max_tokens":8}`, index)
		if response := performRequest(handler, body); response.Code != http.StatusOK {
			t.Fatalf("request %d response = %d %s", index, response.Code, response.Body.String())
		}
	}
	if got, want := backendA.markers(), []string{"direct-0", "direct-2"}; !slices.Equal(got, want) {
		t.Errorf("gpu-a markers = %v, want %v", got, want)
	}
	if got, want := backendB.markers(), []string{"direct-1", "direct-3"}; !slices.Equal(got, want) {
		t.Errorf("gpu-b markers = %v, want %v", got, want)
	}

	// Hold gpu-a: two requests arrive while A is busy. Selection starts at the
	// round-robin cursor on the busy instance A each time and skips to gpu-b.
	entered := make(chan string, 1)
	holderRelease := newTestGate(t)
	backendA.setBlock(func(marker string) {
		entered <- marker
		holderRelease.wait()
	})
	holder := startGatedRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"holder"}],"max_tokens":8}`)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("holder did not reach gpu-a")
	}
	if response := performRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"spillover-1"}],"max_tokens":8}`); response.Code != http.StatusOK {
		t.Fatalf("first spillover response = %d %s, want 200 on gpu-b", response.Code, response.Body.String())
	}
	if response := performRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"spillover-2"}],"max_tokens":8}`); response.Code != http.StatusOK {
		t.Fatalf("second spillover response = %d %s, want 200 on gpu-b", response.Code, response.Body.String())
	}
	if got, want := backendB.markers(), []string{"direct-1", "direct-3", "spillover-1", "spillover-2"}; !slices.Equal(got, want) {
		t.Errorf("gpu-b markers = %v, want %v", got, want)
	}

	// After the holder finishes, the cursor has advanced past gpu-b and the
	// next request returns to gpu-a.
	holderRelease.open()
	if response := <-holder; response.Code != http.StatusOK {
		t.Errorf("holder response = %d %s", response.Code, response.Body.String())
	}
	if response := performRequest(handler, `{"model":"cluster-alias","messages":[{"role":"user","content":"return"}],"max_tokens":8}`); response.Code != http.StatusOK {
		t.Fatalf("return response = %d %s, want 200 on gpu-a", response.Code, response.Body.String())
	}
	if got, want := backendA.markers(), []string{"direct-0", "direct-2", "holder", "return"}; !slices.Equal(got, want) {
		t.Errorf("gpu-a markers = %v, want %v", got, want)
	}
}

func TestInstanceCapacityIsSharedAcrossModels(t *testing.T) {
	t.Parallel()
	backend := newRecordingBackend(t, nil)
	health := healthOnlyServer(t)
	shared := config.Instance{ID: "gpu-a", URL: backend.server.URL, HealthURL: health.URL + "/health", MaxConcurrency: 1}
	models := withQueue([]config.Model{
		{ID: "model-one", Backends: []config.ModelBackend{{InstanceID: "gpu-a", BackendModel: "backend-one"}}},
		{ID: "model-two", Backends: []config.ModelBackend{{InstanceID: "gpu-a", BackendModel: "backend-two"}}},
	}, 4, 100*time.Millisecond)

	// Capacity 1: while model-one holds the only slot, model-two waits and
	// expires with 503 queue_timeout.
	entered := make(chan string, 2)
	release := newTestGate(t)
	backend.setBlock(func(marker string) {
		entered <- marker
		release.wait()
	})
	cfg := queuedConfig(time.Second, []config.Instance{shared}, models)
	handler, checker := newHealthHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	holder := startGatedRequest(handler, `{"model":"model-one","messages":[{"role":"user","content":"hold"}],"max_tokens":8}`)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model-one holder did not reach the backend")
	}
	response := performRequest(handler, `{"model":"model-two","messages":[{"role":"user","content":"wait"}],"max_tokens":8}`)
	if response.Code != http.StatusServiceUnavailable || responseErrorType(t, response.Body.Bytes()) != "queue_timeout" {
		t.Fatalf("model-two response = %d %s, want 503 queue_timeout (shared capacity)", response.Code, response.Body.String())
	}
	release.open()
	if response := <-holder; response.Code != http.StatusOK {
		t.Errorf("holder response = %d %s", response.Code, response.Body.String())
	}

	// Capacity 2: the second model executes concurrently while the first is
	// still held at the backend.
	shared.MaxConcurrency = 2
	cfg = queuedConfig(time.Second, []config.Instance{shared}, models)
	handler, checker = newHealthHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	entered = make(chan string, 2)
	secondRelease := newTestGate(t)
	var firstSlot atomic.Bool
	backend.setBlock(func(marker string) {
		if firstSlot.CompareAndSwap(false, true) {
			entered <- marker
			secondRelease.wait()
		}
	})
	first := startGatedRequest(handler, `{"model":"model-one","messages":[{"role":"user","content":"parallel-one"}],"max_tokens":8}`)
	select {
	case marker := <-entered:
		if marker != "parallel-one" {
			t.Fatalf("first backend marker = %q, want parallel-one", marker)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("model-one request did not reach the backend")
	}
	second := performRequest(handler, `{"model":"model-two","messages":[{"role":"user","content":"parallel-two"}],"max_tokens":8}`)
	if second.Code != http.StatusOK {
		t.Fatalf("model-two concurrent response = %d %s, want 200 while model-one is still held (capacity 2)", second.Code, second.Body.String())
	}
	secondRelease.open()
	if response := <-first; response.Code != http.StatusOK {
		t.Errorf("model-one response = %d %s", response.Code, response.Body.String())
	}
	// Both models executed: the first was still held at the backend when the
	// second completed, so arrival order between them is not the assertion.
	rest := backend.markers()[1:]
	slices.Sort(rest)
	if want := []string{"parallel-one", "parallel-two"}; !slices.Equal(rest, want) {
		t.Errorf("capacity-2 backend markers = %v, want %v", rest, want)
	}
}

func TestIndependentInstanceStaysFreeWhileAnotherModelWaits(t *testing.T) {
	t.Parallel()
	backendA := newHealthBackend(t)
	backendB := newHealthBackend(t)
	models := withQueue([]config.Model{
		{ID: "model-one", Backends: []config.ModelBackend{{InstanceID: "gpu-a", BackendModel: "backend-one"}}},
		{ID: "model-two", Backends: []config.ModelBackend{{InstanceID: "gpu-b", BackendModel: "backend-two"}}},
	}, 4, 100*time.Millisecond)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backendA.instance("gpu-a"), backendB.instance("gpu-b")}, models)
	handler, checker, state := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	entered := make(chan struct{}, 1)
	release := newTestGate(t)
	backendA.setChat(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		release.wait()
		normalChat(w, r)
	})
	holder := startGatedRequest(handler, `{"model":"model-one","messages":[{"role":"user","content":"hold"}],"max_tokens":8}`)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model-one holder did not reach gpu-a")
	}

	// A real waiter of the contended model queues behind the holder.
	waiter := startGatedRequest(handler, `{"model":"model-one","messages":[{"role":"user","content":"wait"}],"max_tokens":8}`)
	waitQueueDepth(t, state, "model-one", 1)

	// model-two maps to a free, healthy instance: it succeeds immediately
	// despite the contention on gpu-a.
	response := performRequest(handler, `{"model":"model-two","messages":[{"role":"user","content":"free"}],"max_tokens":8}`)
	if response.Code != http.StatusOK {
		t.Fatalf("model-two response = %d %s, want immediate 200 on the free instance", response.Code, response.Body.String())
	}
	if backendB.chatCalls.Load() != 1 {
		t.Errorf("gpu-b chat calls = %d, want 1", backendB.chatCalls.Load())
	}

	// Release first, then bound both remaining reads.
	release.open()
	select {
	case recorded := <-waiter:
		if recorded.Code != http.StatusOK {
			t.Errorf("queued model-one waiter response = %d %s, want 200", recorded.Code, recorded.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued model-one waiter did not finish after release")
	}
	select {
	case recorded := <-holder:
		if recorded.Code != http.StatusOK {
			t.Errorf("model-one holder response = %d %s, want 200", recorded.Code, recorded.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("model-one holder did not finish after release")
	}
}

func TestQueueFullRejectsBeyondCapacity(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 1, 3*time.Second))
	handler, checker, state := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	release := newTestGate(t)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		release.wait()
		normalChat(w, r)
	})
	holder := startGatedRequest(handler, validRequestBody)
	waitFor(t, "holder occupies the slot", func() bool {
		return backend.chatCalls.Load() == 1
	})

	waiter := startGatedRequest(handler, validRequestBody)
	waitQueueDepth(t, state, publicModel, 1)
	rejected := performRequest(handler, validRequestBody)
	if rejected.Code != http.StatusTooManyRequests || responseErrorType(t, rejected.Body.Bytes()) != "queue_full" {
		t.Fatalf("overflow response = %d %s, want 429 queue_full", rejected.Code, rejected.Body.String())
	}
	release.open()
	if response := <-waiter; response.Code != http.StatusOK {
		t.Errorf("waiter response = %d %s, want 200 after release", response.Code, response.Body.String())
	}
	<-holder
	if calls := backend.chatCalls.Load(); calls != 2 {
		t.Errorf("chat calls = %d, want 2 (holder + one waiter), the 429 never dispatched", calls)
	}
}

func TestQueuedRequestDispatchesOnHealthRecovery(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: backendModel}))
	handler, checker, state := newDispatchHandler(cfg, io.Discard)

	// The instance starts unavailable: the request queues instead of failing.
	queued := startGatedRequest(handler, validRequestBody)
	waitQueueDepth(t, state, publicModel, 1)
	if backend.chatCalls.Load() != 0 {
		t.Fatalf("chat calls = %d, want 0 while unhealthy", backend.chatCalls.Load())
	}

	// Health recovery wakes the queued waiter without any client retry.
	checker.ProbeOnce(context.Background())
	select {
	case response := <-queued:
		if response.Code != http.StatusOK {
			t.Fatalf("recovered waiter response = %d %s, want 200", response.Code, response.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued request did not dispatch after health recovery")
	}
	if backend.chatCalls.Load() != 1 {
		t.Errorf("chat calls = %d, want 1", backend.chatCalls.Load())
	}
}

func TestQueuedCancellationRemovesWaiterAndReleasesQueue(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 2, 3*time.Second))
	handler, checker, state := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	release := newTestGate(t)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		release.wait()
		normalChat(w, r)
	})
	holder := startGatedRequest(handler, validRequestBody)
	waitFor(t, "holder occupies the slot", func() bool {
		return backend.chatCalls.Load() == 1
	})

	// A waiter's cancellation removes it promptly: its response is the
	// established 502, and the queue slot is free for another waiter.
	cancel, waiter := startCancellableRequest(handler, validRequestBody)
	waitQueueDepth(t, state, publicModel, 1)
	cancel()
	select {
	case response := <-waiter:
		if response.Code != http.StatusBadGateway || responseErrorType(t, response.Body.Bytes()) != "backend_unavailable" {
			t.Fatalf("canceled waiter response = %d %s, want 502 backend_unavailable", response.Code, response.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled waiter did not return")
	}

	// The slot freed by cancellation is usable: a new waiter queues and then
	// dispatches when the holder releases the slot.
	next := startGatedRequest(handler, validRequestBody)
	waitQueueDepth(t, state, publicModel, 1)
	release.open()
	if response := <-next; response.Code != http.StatusOK {
		t.Errorf("next waiter response = %d %s, want 200", response.Code, response.Body.String())
	}
	<-holder
	if calls := backend.chatCalls.Load(); calls != 2 {
		t.Errorf("chat calls = %d, want 2 (holder + next); the canceled waiter never dispatched", calls)
	}
}

func TestCancellationCompetesWithReservationExactlyOnce(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 4, 3*time.Second))
	handler, checker, state := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	release := newTestGate(t)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		release.wait()
		normalChat(w, r)
	})
	holder := startGatedRequest(handler, validRequestBody)
	waitFor(t, "holder occupies the slot", func() bool {
		return backend.chatCalls.Load() == 1
	})

	// Race cancellation against the holder's release after the waiter is
	// confirmed enqueued. Either interleaving is valid: the waiter completes
	// with 502 (canceled before or right after assignment; an assigned-but-
	// canceled handler never POSTs) or, if cancellation lands too late, with
	// the dispatch it already won. The waiter is never retried and the slot is
	// released exactly once.
	cancel, waiter := startCancellableRequest(handler, validRequestBody)
	waitQueueDepth(t, state, publicModel, 1)
	go cancel()
	release.open()
	if holderResponse := <-holder; holderResponse.Code != http.StatusOK {
		t.Errorf("holder response = %d %s, want 200", holderResponse.Code, holderResponse.Body.String())
	}
	response := <-waiter
	if response.Code != http.StatusOK && response.Code != http.StatusBadGateway {
		t.Fatalf("waiter response = %d %s, want 200 or 502", response.Code, response.Body.String())
	}
	if response.Code == http.StatusBadGateway && responseErrorType(t, response.Body.Bytes()) != "backend_unavailable" {
		t.Fatalf("canceled waiter response = %d %s, want 502 backend_unavailable", response.Code, response.Body.String())
	}

	// A later request always succeeds, and at most one backend POST is ever
	// attributable to the waiter (no double release, no redispatch).
	followUp := performRequest(handler, validRequestBody)
	if followUp.Code != http.StatusOK {
		t.Fatalf("follow-up response = %d %s, want 200 (reservation released exactly once)", followUp.Code, followUp.Body.String())
	}
	if calls := backend.chatCalls.Load(); calls < 2 || calls > 3 {
		t.Errorf("chat calls = %d, want 2 or 3 (holder + follow-up, at most one for the waiter)", calls)
	}
}

func TestBackendErrorReleasesCapacityWithoutRetry(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 4, 3*time.Second))
	handler, checker := newHealthHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	// The holder fails with a backend HTTP 500 (no demotion): the waiter
	// behind it must receive the released capacity, and the failed request is
	// never retried.
	failOnce := atomic.Bool{}
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		if failOnce.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		normalChat(w, r)
	})
	failed := performRequest(handler, validRequestBody)
	if failed.Code != http.StatusInternalServerError || responseErrorType(t, failed.Body.Bytes()) != "backend_error" {
		t.Fatalf("holder response = %d %s, want 500 backend_error", failed.Code, failed.Body.String())
	}
	waiter := performRequest(handler, validRequestBody)
	if waiter.Code != http.StatusOK {
		t.Fatalf("waiter response = %d %s, want 200 after capacity release", waiter.Code, waiter.Body.String())
	}
	if calls := backend.chatCalls.Load(); calls != 2 {
		t.Errorf("chat calls = %d, want 2 (one failed attempt + one dispatch), no retry", calls)
	}
}

// gatedResponseWriter blocks every body Write until its gate opens. It models
// a downstream client that stops reading only after the backend already
// completed: the scheduler must free the execution slot before the client
// response write can proceed.
type gatedResponseWriter struct {
	http.ResponseWriter
	gate *testGate
}

func (w *gatedResponseWriter) Write(data []byte) (int, error) {
	w.gate.wait()
	return w.ResponseWriter.Write(data)
}

// startGatedWriteRequest runs one chat request whose client response writes
// block on the given gate, and reports the recorded response.
func startGatedWriteRequest(handler http.Handler, gate *testGate, body string) chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(&gatedResponseWriter{ResponseWriter: recorder, gate: gate}, request)
		done <- recorder
	}()
	return done
}

func TestCompletedBackendFreesSlotBeforeClientWrite(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 4, 3*time.Second))
	handler, checker, _ := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	writeGate := newTestGate(t)
	first := startGatedWriteRequest(handler, writeGate, validRequestBody)
	waitFor(t, "first request reached the backend", func() bool {
		return backend.chatCalls.Load() == 1
	})

	// The backend has answered, so the first handler is now blocked inside its
	// client response write. The execution slot must already be free: a second
	// request dispatches and completes without opening the write gate.
	second := performRequest(handler, validRequestBody)
	if second.Code != http.StatusOK {
		t.Fatalf("second response = %d %s, want 200 while the first client write is blocked", second.Code, second.Body.String())
	}

	writeGate.open()
	if response := <-first; response.Code != http.StatusOK {
		t.Errorf("first response = %d %s, want 200", response.Code, response.Body.String())
	}
	if calls := backend.chatCalls.Load(); calls != 2 {
		t.Errorf("chat calls = %d, want 2", calls)
	}
}

func TestBeginShutdownWakesQueuedWaiters(t *testing.T) {
	t.Parallel()
	backend := newHealthBackend(t)
	cfg := queuedConfig(time.Second,
		[]config.Instance{backend.instance("gpu-a")},
		withQueue([]config.Model{{ID: publicModel, Backends: []config.ModelBackend{
			{InstanceID: "gpu-a", BackendModel: backendModel},
		}}}, 4, 3*time.Second))
	handler, checker, state := newDispatchHandler(cfg, io.Discard)
	checker.ProbeOnce(context.Background())

	release := newTestGate(t)
	backend.setChat(func(w http.ResponseWriter, r *http.Request) {
		release.wait()
		normalChat(w, r)
	})
	holder := startGatedRequest(handler, validRequestBody)
	waitFor(t, "holder occupies the slot", func() bool {
		return backend.chatCalls.Load() == 1
	})
	waiter := startGatedRequest(handler, validRequestBody)
	waitQueueDepth(t, state, publicModel, 1)

	state.BeginShutdown()
	select {
	case response := <-waiter:
		if response.Code != http.StatusServiceUnavailable || responseErrorType(t, response.Body.Bytes()) != "scheduler_shutting_down" {
			t.Fatalf("waiter response = %d %s, want 503 scheduler_shutting_down", response.Code, response.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queued waiter was not woken by BeginShutdown")
	}
	// New admissions stop too, and the monitor reports not-ready.
	rejected := performRequest(handler, validRequestBody)
	if rejected.Code != http.StatusServiceUnavailable || responseErrorType(t, rejected.Body.Bytes()) != "scheduler_shutting_down" {
		t.Errorf("post-drain admission = %d %s, want 503 scheduler_shutting_down", rejected.Code, rejected.Body.String())
	}
	release.open()
	if response := <-holder; response.Code != http.StatusOK {
		t.Errorf("in-flight holder response = %d %s, want 200 (drain does not cancel assigned work)", response.Code, response.Body.String())
	}
	if status := performMonitorStatus(t, handler); status.Ready {
		t.Error("monitor status ready = true after BeginShutdown, want false")
	}
}
