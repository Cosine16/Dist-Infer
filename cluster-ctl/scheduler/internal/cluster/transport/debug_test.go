package transport

import (
	"context"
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

const testAdmin = "test-only-debug-credential-123456"
const debugURL = "/api/v1/debug"

func debugConfig(t *testing.T, url, timeout string) config.Config {
	t.Helper()
	t.Setenv("CLUSTER_ADMIN_TOKEN", testAdmin)
	raw := singleSlotConfigJSON(url, `"1s"`)
	return loadTestConfig(t, fmt.Sprintf(`{"debug":{"enabled":true,"capacity":1,"timeout":%q},`, timeout)+raw[1:])
}

func debugRequest(h http.Handler, token, body string) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, debugURL, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:8000"
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type debugView struct {
	Session  string
	Revision int
	Enabled  bool
	Rule     string
	Waiting  []struct {
		ID, Model string
		Steps     []struct{ Stage string }
	}
}

func inspectDebug(t *testing.T, h http.Handler) debugView {
	t.Helper()
	var view debugView
	w := debugRequest(h, testAdmin, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || view.Session == "" || view.Waiting == nil || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("debug %d %s", w.Code, w.Body)
	}
	return view
}

func TestDebugAccess(t *testing.T) {
	raw := testConfig("http://localhost:9000")
	if debugRequest(newTestHandler(raw, io.Discard), testAdmin, "").Code != 404 {
		t.Fatal("enabled by default")
	}
	cfg := debugConfig(t, "http://localhost:9000", "30s")
	if cfg.ServerWriteTimeout() != 90*time.Second {
		t.Fatal(cfg.ServerWriteTimeout())
	}
	var logs strings.Builder
	h := newTestHandler(cfg, &logs)
	for _, body := range []string{"", `{"action":"enable"}`} {
		if debugRequest(h, "secret-bad-token", body).Code != 401 {
			t.Fatal("unauthorized access")
		}
	}
	if inspectDebug(t, h).Enabled || strings.Contains(logs.String(), "secret-bad-token") || strings.Contains(logs.String(), testAdmin) {
		t.Fatal(logs.String())
	}
}

func debugBody(view debugView, action, model, id string) string {
	data, _ := json.Marshal(map[string]any{"session": view.Session, "revision": view.Revision, "action": action, "model": model, "id": id})
	return string(data)
}

func command(t *testing.T, h http.Handler, action, model, id string, want int) {
	t.Helper()
	w := debugRequest(h, testAdmin, debugBody(inspectDebug(t, h), action, model, id))
	if w.Code != want {
		t.Fatalf("%s %d %s", action, w.Code, w.Body)
	}
}

func armDebug(t *testing.T, h http.Handler) {
	t.Helper()
	command(t, h, "enable", "", "", 200)
	command(t, h, "arm", publicModel, "", 200)
}

func waitHeld(t *testing.T, h http.Handler) string {
	t.Helper()
	var id string
	waitFor(t, "debug hold", func() bool {
		v := inspectDebug(t, h)
		if len(v.Waiting) != 1 {
			return false
		}
		row := v.Waiting[0]
		if v.Rule != "" || row.Model != publicModel || len(row.Steps) != 3 || row.Steps[2].Stage != "debug_hit" {
			t.Fatal(v)
		}
		id = row.ID
		return true
	})
	return id
}

func TestDebugOneShotRelease(t *testing.T) {
	b := newHealthBackend(t)
	var logs strings.Builder
	cfg := debugConfig(t, b.server.URL, "5s")
	h, checker := newHealthHandler(cfg, &logs)
	checker.ProbeOnce(context.Background())
	armDebug(t, h)
	performRequest(h, "{")
	performRequest(h, strings.Replace(validRequestBody, publicModel, "unknown", 1))
	pinned(h, "no-such-target", validRequestBody)
	if inspectDebug(t, h).Rule != publicModel {
		t.Fatal("invalid request consumed rule")
	}
	first := startGatedRequest(h, validRequestBody)
	id := waitHeld(t, h)
	view := performMonitorStatus(t, h)
	if view.Waiting[publicModel] != 0 || len(view.BackendInstances[0].Jobs) != 0 || b.chatCalls.Load() != 0 {
		t.Fatal(view)
	}
	if w := performRequest(h, validRequestBody); w.Code != 200 {
		t.Fatal(w.Body)
	}
	checker.ProbeOnce(context.Background())
	if len(performMonitorStatus(t, h).BackendInstances[0].Probes) < 2 {
		t.Fatal("health stalled")
	}
	command(t, h, "release", "", id, 200)
	response := <-first
	if response.Code != 200 || response.Header().Get("X-Request-ID") != id || b.chatCalls.Load() != 2 {
		t.Fatal(response.Body)
	}
	command(t, h, "release", "", id, 409)
	checkStages(t, readTrace(t, h, id), "received validation debug_hit debug_released decision dispatched executed finished")
	for _, key := range []string{`"actor":"admin"`, `"action":"release"`, `"result":"ok"`, `"debug_ms":`, id} {
		if !strings.Contains(logs.String(), key) {
			t.Fatal(key)
		}
	}
	for _, secret := range []string{backendModel, "private prompt", testAdmin, b.server.URL} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("unsafe log")
		}
	}
}

func TestDebugBoundedWait(t *testing.T) {
	b := newHealthBackend(t)
	h := newTestHandler(debugConfig(t, b.server.URL, "2s"), io.Discard)
	armDebug(t, h)
	first := startGatedRequest(h, validRequestBody)
	id := waitHeld(t, h)
	command(t, h, "arm", publicModel, "", 200)
	second := performRequest(h, validRequestBody)
	if second.Code != 429 || responseErrorType(t, second.Body.Bytes()) != "debug_queue_full" || inspectDebug(t, h).Rule != "" {
		t.Fatalf("overflow %d %s", second.Code, second.Body)
	}
	command(t, h, "cancel", "", id, 200)
	w := <-first
	if w.Code != 409 || responseErrorType(t, w.Body.Bytes()) != "debug_canceled" || b.chatCalls.Load() != 0 || !performMonitorStatus(t, h).BackendInstances[0].Available {
		t.Fatal(w.Body)
	}
	checkStages(t, readTrace(t, h, id), "received validation debug_hit debug_canceled finished")
	h = newTestHandler(debugConfig(t, b.server.URL, "40ms"), io.Discard)
	armDebug(t, h)
	w = performRequest(h, validRequestBody)
	id = w.Header().Get("X-Request-ID")
	if w.Code != 504 || responseErrorType(t, w.Body.Bytes()) != "debug_timeout" || b.chatCalls.Load() != 0 {
		t.Fatal(w.Body)
	}
	command(t, h, "release", "", id, 409)
	detail := readTrace(t, h, id)
	checkStages(t, detail, "received validation debug_hit debug_timeout finished")
	if detail["debug_wait_us"].(float64) < 40000 || len(inspectDebug(t, h).Waiting) != 0 {
		t.Fatal(detail)
	}
}

func TestDebugLifecycle(t *testing.T) {
	for _, action := range []string{"disable", "disconnect", "drain", "race"} {
		t.Run(action, func(t *testing.T) {
			b := newHealthBackend(t)
			h, checker, state := newDispatchHandler(debugConfig(t, b.server.URL, "3s"), io.Discard)
			checker.ProbeOnce(context.Background())
			armDebug(t, h)
			command(t, h, "disarm", "", "", 200)
			if inspectDebug(t, h).Rule != "" {
				t.Fatal("rule not withdrawn")
			}
			command(t, h, "arm", publicModel, "", 200)
			cancel, done := startCancellableRequest(h, validRequestBody)
			defer cancel()
			id := waitHeld(t, h)
			snapshot := inspectDebug(t, h)
			stale := snapshot
			stale.Session = "previous"
			if debugRequest(h, testAdmin, debugBody(stale, "release", "", id)).Code != 409 {
				t.Fatal("old session accepted")
			}
			var wantCalls int32
			status := 409
			switch action {
			case "disable":
				command(t, h, "disable", "", "", 200)
			case "disconnect":
				cancel()
				status = 502
			case "drain":
				state.BeginShutdown()
				status = 503
			case "race":
				codes := make(chan int, 2)
				for _, name := range []string{"release", "cancel"} {
					go func() { codes <- debugRequest(h, testAdmin, debugBody(snapshot, name, "", id)).Code }()
				}
				a, c := <-codes, <-codes
				if !(a == 200 && c == 409 || a == 409 && c == 200) {
					t.Fatalf("command race: %d %d", a, c)
				}
			}
			w := <-done
			if action == "race" && w.Code == 200 {
				wantCalls = 1
				status = 200
			}
			if w.Code != status || b.chatCalls.Load() != wantCalls || len(inspectDebug(t, h).Waiting) != 0 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			command(t, h, "release", "", id, 409)
		})
	}
}

func TestDebugReleaseJoinsCurrentFIFO(t *testing.T) {
	b := newHealthBackend(t)
	gate := newTestGate(t)
	defer gate.open()
	b.setChat(func(w http.ResponseWriter, r *http.Request) { gate.wait(); normalChat(w, r) })
	h := newTestHandler(debugConfig(t, b.server.URL, "5s"), io.Discard)
	armDebug(t, h)
	first := startGatedRequest(h, validRequestBody)
	id := waitHeld(t, h)
	second := startGatedRequest(h, validRequestBody)
	waitFor(t, "slot taken", func() bool { return b.chatCalls.Load() == 1 })
	command(t, h, "release", "", id, 200)
	waitFor(t, "released into model queue", func() bool { return performMonitorStatus(t, h).Waiting[publicModel] == 1 })
	gate.open()
	if (<-second).Code != 200 || (<-first).Code != 200 || b.chatCalls.Load() != 2 {
		t.Fatal("dispatch count")
	}
	checkStages(t, readTrace(t, h, id), "received validation debug_hit debug_released decision queued decision dispatched executed finished")
}

func TestDebugSimultaneousMatchAndPrivateWait(t *testing.T) {
	b := newHealthBackend(t)
	h := newTestHandler(debugConfig(t, b.server.URL, "3s"), io.Discard)
	armDebug(t, h)
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for i := 0; i < 2; i++ {
		go func() { <-start; responses <- performRequest(h, validRequestBody) }()
	}
	close(start)
	id := waitHeld(t, h)
	w := <-responses
	if w.Code != 200 || w.Header().Get("X-Request-ID") == id {
		t.Fatal("wrong winner")
	}
	view := httptest.NewRecorder()
	h.ServeHTTP(view, httptest.NewRequest("GET", tracePath+"/"+id, nil))
	if view.Code != 404 {
		t.Fatal("public live debug details")
	}
	command(t, h, "cancel", "", id, 200)
	if (<-responses).Code != 409 || b.chatCalls.Load() != 1 {
		t.Fatal("capture was not atomic")
	}
}

func TestDebugStableOrder(t *testing.T) {
	cfg := debugConfig(t, "http://localhost:9000", "5s")
	cfg.Debug.Capacity = 2
	h := newTestHandler(cfg, io.Discard)
	armDebug(t, h)
	first := startGatedRequest(h, validRequestBody)
	id := waitHeld(t, h)
	command(t, h, "arm", publicModel, "", 200)
	second := startGatedRequest(h, validRequestBody)
	defer func() { command(t, h, "disable", "", "", 200); <-first; <-second }()
	waitFor(t, "second hold", func() bool { return len(inspectDebug(t, h).Waiting) == 2 })
	for i := 0; i < 50; i++ {
		if inspectDebug(t, h).Waiting[0].ID != id {
			t.Fatal("refresh moved the first request's action buttons")
		}
	}
}
