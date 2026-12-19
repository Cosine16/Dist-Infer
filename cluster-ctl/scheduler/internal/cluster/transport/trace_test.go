package transport

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

const tracePath = "/api/v1/monitor/requests"

func readTrace(t *testing.T, h http.Handler, id string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", tracePath+"/"+id, nil))
	var detail map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &detail) != nil || detail["id"] != id {
		t.Fatalf("trace %q: %d %s", id, w.Code, w.Body)
	}
	return detail
}

func TestTraceValidationRedactsUnknownModel(t *testing.T) {
	var logs strings.Builder
	h := newTestHandler(testConfig("http://127.0.0.1:8081"), &logs)
	for _, body := range []string{"{", strings.Replace(validRequestBody, publicModel, "secret-path", 1)} {
		w := performRequest(h, body)
		id := w.Header().Get("X-Request-ID")
		trace := readTrace(t, h, id)
		data, _ := json.Marshal(trace)
		if trace["outcome"] != "validation_rejected" || trace["model"] != "" || len(trace["steps"].([]any)) != 3 || !strings.Contains(logs.String(), id) || strings.Contains(logs.String()+string(data), "secret") {
			t.Fatalf("%s %s", data, logs.String())
		}
	}
}

func checkStages(t *testing.T, trace map[string]any, want string) []map[string]any {
	t.Helper()
	var stages []string
	var rows []map[string]any
	var last float64
	for _, value := range trace["steps"].([]any) {
		step := value.(map[string]any)
		if step["elapsed_us"].(float64) < last {
			t.Fatal(trace)
		}
		last = step["elapsed_us"].(float64)
		stages = append(stages, step["stage"].(string))
		rows = append(rows, step)
	}
	if strings.Join(stages, " ") != want || last > trace["elapsed_us"].(float64) {
		t.Fatalf("want %s, got %v", want, trace)
	}
	return rows
}

func TestTraceConcurrentChoiceSurvivesRelease(t *testing.T) {
	gate := newTestGate(t)
	defer gate.open()
	a, b := newHealthBackend(t), newHealthBackend(t)
	a.setChat(func(w http.ResponseWriter, r *http.Request) { gate.wait(); normalChat(w, r) })
	b.setChat(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"secret reply"},"finish_reason":"stop"}]}`)
	})
	cfg := queuedConfig(5*time.Second, []config.Instance{a.instance("a"), b.instance("b")}, singleModel(config.ModelBackend{InstanceID: "a", BackendModel: backendModel}, config.ModelBackend{InstanceID: "b", BackendModel: backendModel}))
	h := newTestHandler(cfg, io.Discard)
	first := startGatedRequest(h, validRequestBody)
	waitFor(t, "busy A", func() bool { return a.chatCalls.Load() == 1 })
	id := performMonitorStatus(t, h).BackendInstances[0].Jobs[0].ID
	active := readTrace(t, h, id)
	if active["outcome"] != "processing" {
		t.Fatal(active)
	}
	activeSteps := checkStages(t, active, "received validation decision dispatched")
	if activeSteps[2]["candidates"].([]any)[1].(map[string]any)["reason"] != "unchecked" {
		t.Fatal(active)
	}
	performRequest(h, validRequestBody) // B moves the cursor back to A.
	short := performRequest(h, validRequestBody)
	gate.open()
	if (<-first).Header().Get("X-Request-ID") != id || b.chatCalls.Load() != 2 {
		t.Fatal("misrouted requests")
	}
	detail := readTrace(t, h, short.Header().Get("X-Request-ID"))
	steps := checkStages(t, detail, "received validation decision dispatched executed finished")
	choice := steps[2]
	rows := choice["candidates"].([]any)
	busy, selected := rows[0].(map[string]any), rows[1].(map[string]any)
	if choice["cursor"] != "a" || busy["reason"] != "full" || busy["in_flight"] != float64(1) || busy["capacity"] != float64(1) || selected["instance"] != "b" || selected["reason"] != "selected" || selected["in_flight"] != float64(0) || detail["model"] != publicModel || detail["outcome"] != "completed" {
		t.Fatal(detail)
	}
	data, _ := json.Marshal(detail)
	for _, secret := range []string{backendModel, "private prompt", "secret reply", "127.0.0.1"} {
		if strings.Contains(string(data), secret) {
			t.Fatal(string(data))
		}
	}
}

func TestTraceQueueAndTerminals(t *testing.T) {
	gate := newTestGate(t)
	defer gate.open()
	a := newHealthBackend(t)
	a.setChat(func(w http.ResponseWriter, r *http.Request) { gate.wait(); normalChat(w, r) })
	b := newHealthBackend(t)
	secondGate := newTestGate(t)
	defer secondGate.open()
	b.setChat(func(w http.ResponseWriter, r *http.Request) { secondGate.wait(); normalChat(w, r) })
	cfg := queuedConfig(5*time.Second, []config.Instance{a.instance("a"), b.instance("b")}, singleModel(
		config.ModelBackend{InstanceID: "a", BackendModel: backendModel},
		config.ModelBackend{InstanceID: "b", BackendModel: backendModel},
	))
	cfg.Models[0].QueueCapacity = 2
	cfg.Models[0].QueueTimeout.Duration = 3 * time.Second
	h := newTestHandler(cfg, io.Discard)
	holder := startGatedRequest(h, validRequestBody)
	waitFor(t, "holder", func() bool { return a.chatCalls.Load() == 1 })
	second := startGatedRequest(h, validRequestBody)
	waitFor(t, "both busy", func() bool { return b.chatCalls.Load() == 1 })
	queued := startGatedRequest(h, validRequestBody)
	waitFor(t, "one waiting", func() bool { return performMonitorStatus(t, h).Waiting[publicModel] == 1 })
	cancel, canceled := startCancellableRequest(h, validRequestBody)
	defer cancel()
	waitFor(t, "two waiting", func() bool { return performMonitorStatus(t, h).Waiting[publicModel] == 2 })
	denied := pinned(h, "b", validRequestBody)
	full := performRequest(h, validRequestBody)
	cancel()
	aborted := <-canceled
	gate.open()
	<-holder
	completed := <-queued
	secondGate.open()
	<-second
	deniedTrace := readTrace(t, h, denied.Header().Get("X-Request-ID"))
	deniedSteps := checkStages(t, deniedTrace, "received validation finished")
	if deniedTrace["outcome"] != "instance_busy" || deniedSteps[2]["reason"] != "fifo" {
		t.Fatal(deniedTrace)
	}
	for _, tc := range []struct {
		response        *httptest.ResponseRecorder
		outcome, stages string
	}{
		{completed, "completed", "decision queued decision dispatched executed finished"},
		{aborted, "canceled", "queued finished"},
		{full, "queue_full", "finished"},
	} {
		detail := readTrace(t, h, tc.response.Header().Get("X-Request-ID"))
		steps := checkStages(t, detail, "received validation "+tc.stages)
		if detail["outcome"] != tc.outcome {
			t.Fatal(detail)
		}
		if tc.response == completed && (steps[3]["reason"] != "no_capacity" || steps[4]["reason"] != "capacity_available" || steps[4]["elapsed_us"].(float64) <= steps[3]["elapsed_us"].(float64)) {
			t.Fatal(steps)
		}
		if tc.response == completed {
			candidates := steps[2]["candidates"].([]any)
			if len(candidates) != 2 || candidates[0].(map[string]any)["reason"] != "full" || candidates[1].(map[string]any)["reason"] != "full" || steps[4]["candidates"].([]any)[0].(map[string]any)["instance"] != "a" {
				t.Fatal(steps)
			}
		}
		if tc.response == aborted && steps[2]["reason"] != "fifo" {
			t.Fatal(steps)
		}
	}
	a.setChat(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "secret failure", 500) })
	failure := readTrace(t, h, pinned(h, "a", validRequestBody).Header().Get("X-Request-ID"))
	data, _ := json.Marshal(failure)
	if failure["outcome"] != "backend_error" || strings.Contains(string(data), "secret") {
		t.Fatal(failure)
	}
}

func TestTraceRetentionAndRestart(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:8081")
	h := newTestHandler(cfg, io.Discard)
	first := performRequest(h, "{")
	session := first.Header().Get("X-Monitor-Session")
	id := first.Header().Get("X-Request-ID")
	fetch := func(method, path string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, tracePath+path, nil)
		r.Header.Set("X-Monitor-Session", session)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	fetch("POST", "", 405)
	fetch("GET", "?token=secret", 400)
	var last string
	for i := 0; i < 128; i++ {
		last = performRequest(h, "{").Header().Get("X-Request-ID")
	}
	var list struct {
		Session  string
		Requests []struct{ ID string }
	}
	if json.Unmarshal([]byte(fetch("GET", "", 200)), &list) != nil || len(list.Requests) != 128 || list.Requests[0].ID != last || session == "" || session != list.Session {
		t.Fatal("invalid history")
	}
	fetch("GET", "/"+id, 410)
	h = newTestHandler(cfg, io.Discard)
	if performRequest(h, "{").Header().Get("X-Request-ID") != id {
		t.Fatal("expected ID reuse")
	}
	fetch("GET", "/"+id, 409)
}

func TestTraceTimeoutEndsBeforeClientWrite(t *testing.T) {
	h, _ := newHealthHandler(testConfig("http://127.0.0.1:8081"), io.Discard)
	gate := newTestGate(t)
	defer gate.open()
	done := startGatedWriteRequest(h, gate, validRequestBody)
	var id string
	waitFor(t, "timeout event", func() bool {
		for _, e := range performMonitorStatus(t, h).Events {
			if e.Kind == "queue_timeout" {
				id = e.ID
				return true
			}
		}
		return false
	})
	var trace map[string]any
	waitFor(t, "terminal before write", func() bool {
		trace = readTrace(t, h, id)
		return trace["outcome"] != "processing"
	})
	steps := checkStages(t, trace, "received validation decision queued finished")
	if trace["outcome"] != "queue_timeout" || steps[2]["candidates"].([]any)[0].(map[string]any)["reason"] != "unavailable" {
		t.Fatal(trace)
	}
	gate.open()
	<-done
}

func TestTraceTruncationKeepsPinnedWinner(t *testing.T) {
	backend := newHealthBackend(t)
	cfg := testConfig(backend.server.URL)
	for n := 1; n <= 40; n++ {
		id := fmt.Sprintf("gpu-%d", n)
		cfg.Instances = append(cfg.Instances, backend.instance(id))
		cfg.Models[0].Backends = append(cfg.Models[0].Backends, config.ModelBackend{InstanceID: id, BackendModel: backendModel})
	}
	unhealthy, _ := newHealthHandler(cfg, io.Discard)
	rejected := pinned(unhealthy, "gpu-40", validRequestBody)
	skipped := readTrace(t, unhealthy, rejected.Header().Get("X-Request-ID"))
	failed := checkStages(t, skipped, "received validation decision finished")
	last := failed[2]["candidates"].([]any)[31].(map[string]any)
	if last["instance"] != "gpu-40" || last["reason"] != "unavailable" {
		t.Fatal(last)
	}
	h := newTestHandler(cfg, io.Discard)
	response := pinned(h, "gpu-40", validRequestBody)
	trace := readTrace(t, h, response.Header().Get("X-Request-ID"))
	steps := checkStages(t, trace, "received validation decision dispatched executed finished")
	candidates := steps[2]["candidates"].([]any)
	if trace["truncated"] != true || len(candidates) != 32 || candidates[31].(map[string]any)["instance"] != "gpu-40" || candidates[31].(map[string]any)["reason"] != "selected" {
		t.Fatal(trace)
	}
}

func TestTraceCanceledExecutionMatchesEvent(t *testing.T) {
	a := newHealthBackend(t)
	gate := newTestGate(t)
	defer gate.open()
	a.setChat(func(w http.ResponseWriter, r *http.Request) { gate.wait(); normalChat(w, r) })
	h := newTestHandler(testConfig(a.server.URL), io.Discard)
	cancel, done := startCancellableRequest(h, validRequestBody)
	defer cancel()
	waitFor(t, "executing", func() bool { return a.chatCalls.Load() == 1 })
	cancel()
	response := <-done
	id := response.Header().Get("X-Request-ID")
	trace := readTrace(t, h, id)
	checkStages(t, trace, "received validation decision dispatched executed finished")
	events := performMonitorStatus(t, h).Events
	if e := events[len(events)-1]; e.ID != id || e.Kind != "canceled" || trace["outcome"] != e.Kind {
		t.Fatalf("%v %v", e, trace)
	}
}
