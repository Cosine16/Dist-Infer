package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

func managedHTTP(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("CLUSTER_ADMIN_TOKEN", strings.Repeat("a", 32))
	t.Setenv("CLUSTER_JOIN_TOKEN", strings.Repeat("j", 32))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := loadTestConfig(t, `{"managed_only":true,"listen_address":"127.0.0.1:8080"}`)
	state := scheduler.NewDispatchState(cfg)
	chat := NewHandler(cfg, state, discovery.New(cfg, state), runtime.NewExecutor(5*time.Second), slog.New(slog.NewTextHandler(io.Discard, nil)))
	return Management(ctx, chat, cfg.Monitor)
}

func joinBackend(t *testing.T, h http.Handler, node string, b *recordingBackend, slots int) func(string) {
	t.Helper()
	port := b.server.Listener.Addr().(*net.TCPAddr).Port
	token := strings.Repeat(node, 32)
	post := func(path, key, body string) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/v1/nodes/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	post("register", strings.Repeat("j", 32), fmt.Sprintf(`{"id":%q,"token":%q,"port":%d}`, node, token, port))
	row := fmt.Sprintf(`[{"id":"one","publicModel":%q,"capacity":%d,"port":%d}]`, publicModel, slots, port)
	sync := func(status string) {
		t.Helper()
		path := node + "/sync"
		switch status {
		case "online":
			post(path, token, row)
		case "unavailable":
			post(path+"?unavailable="+publicModel, token, "[]")
		case "removed":
			post(path, token, "[]")
		default:
			t.Fatal(status)
		}
	}
	sync("online")
	return sync
}

func TestManagedHTTPRecovery(t *testing.T) {
	h := managedHTTP(t)
	b := newRecordingBackend(t, nil)
	publish := joinBackend(t, h, "remote", b, 1)
	check := func(code int, kind string) {
		t.Helper()
		w := performRequest(h, validRequestBody)
		if w.Code != code || kind != "" && responseErrorType(t, w.Body.Bytes()) != kind {
			t.Fatalf("want %d %s, got %d %s", code, kind, w.Code, w.Body.String())
		}
	}
	check(200, "")
	publish("unavailable")
	check(503, "model_unavailable")
	publish("online")
	check(200, "")
	publish("removed")
	check(404, "model_not_found")
	if len(b.markers()) != 2 {
		t.Fatal(b.markers())
	}
}

func awaitChat(t *testing.T, done <-chan *httptest.ResponseRecorder) {
	t.Helper()
	select {
	case r := <-done:
		if r.Code != 200 {
			t.Fatalf("chat: %d %s", r.Code, r.Body.String())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("chat did not finish")
	}
}

func TestManagedHTTPDrain(t *testing.T) {
	h := managedHTTP(t)
	b := newRecordingBackend(t, nil)
	first := newTestGate(t)
	second := newTestGate(t)
	b.setBlock(func(marker string) {
		if marker == "first" {
			first.wait()
		} else {
			second.wait()
		}
	})
	publish := joinBackend(t, h, "remote", b, 2)
	start := func(marker string) chan *httptest.ResponseRecorder {
		return startGatedRequest(h, strings.Replace(validRequestBody, "private prompt", marker, 1))
	}
	one := start("first")
	two := start("second")
	waitFor(t, "both requests in flight", func() bool {
		rows := performMonitorStatus(t, h).BackendInstances
		return len(rows) == 1 && len(rows[0].Jobs) == 2
	})
	publish("removed")
	second.open()
	awaitChat(t, two)
	rows := performMonitorStatus(t, h).BackendInstances
	if len(rows) != 1 || rows[0].Available || len(rows[0].Jobs) != 1 {
		t.Fatalf("partial drain: %+v", rows)
	}
	first.open()
	awaitChat(t, one)
	snapshot := performMonitorStatus(t, h)
	if len(snapshot.BackendInstances) != 0 || len(snapshot.Events) != 2 {
		t.Fatalf("final drain: %+v", snapshot)
	}
}

func TestManagedHTTPPair(t *testing.T) {
	h := managedHTTP(t)
	remote := newRecordingBackend(t, nil)
	local := newRecordingBackend(t, nil)
	publish := joinBackend(t, h, "remote", remote, 1)
	joinBackend(t, h, "local", local, 1)
	chat := func(marker string) {
		t.Helper()
		r := performRequest(h, strings.Replace(validRequestBody, "private prompt", marker, 1))
		if r.Code != 200 {
			t.Fatalf("%s: %s", marker, r.Body.String())
		}
	}
	chat("one")
	chat("two")
	chat("three")
	chat("four")
	if strings.Join(remote.markers(), ",") != "one,three" || strings.Join(local.markers(), ",") != "two,four" {
		t.Fatal(remote.markers(), local.markers())
	}
	gate := newTestGate(t)
	block := func(string) { gate.wait() }
	remote.setBlock(block)
	local.setBlock(block)
	var calls []chan *httptest.ResponseRecorder
	for i := 0; i < 6; i++ {
		calls = append(calls, startGatedRequest(h, validRequestBody))
	}
	waitFor(t, "two slots occupied and four waiting", func() bool {
		s := performMonitorStatus(t, h)
		return len(s.BackendInstances) == 2 && len(s.BackendInstances[0].Jobs) == 1 && len(s.BackendInstances[1].Jobs) == 1 && s.Waiting[publicModel] == 4
	})
	gate.open()
	for _, done := range calls {
		awaitChat(t, done)
	}
	if len(remote.markers())+len(local.markers()) != 10 {
		t.Fatal("unexpected dispatch count")
	}
	before := len(remote.markers())
	publish("unavailable")
	chat("failover")
	if len(remote.markers()) != before || !strings.HasSuffix(strings.Join(local.markers(), ","), "failover") {
		t.Fatal("wrong failover target")
	}
	publish("online")
	chat("five")
	chat("six")
	if len(remote.markers()) != before+1 {
		t.Fatal("rotation did not recover")
	}
}

func TestMonitorManagedHeartbeat(t *testing.T) {
	h := managedHTTP(t)
	joinBackend(t, h, "remote", newRecordingBackend(t, nil), 1)
	token := strings.Repeat("remote", 32)
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest("POST", "/api/v1/nodes/remote/heartbeat", strings.NewReader(`{"kind":"pc","arch":"amd64","cpus":8}`))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/monitor/status", nil))
	var snapshot monitorStatus
	if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Devices) != 1 || strings.Contains(w.Body.String(), token) {
		t.Fatal("duplicate device or exposed credential")
	}
	d := snapshot.Devices[0]
	if d.ID != "manager-remote" || d.Kind != "pc" || d.Heartbeat == nil || d.Heartbeat.Status != "online" || d.Heartbeat.CPUs != 8 || d.Heartbeat.Seen.IsZero() {
		t.Fatal(d)
	}
	if len(d.Services) != 1 || d.Services[0].Instance != "manager:remote:one" || len(d.Services[0].Models) != 1 || d.Services[0].Models[0] != publicModel {
		t.Fatal(d.Services)
	}
}
