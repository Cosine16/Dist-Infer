package transport

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

type managedNodeFixture struct {
	t                  *testing.T
	n                  *nodes
	state              *scheduler.DispatchState
	join, admin, token string
}

func newManagedNodeFixture(t *testing.T) *managedNodeFixture {
	t.Helper()
	join := strings.Repeat("a", 32)
	admin := strings.Repeat("b", 32)
	token := strings.Repeat("c", 32)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/api/v1/system" {
			t.Error("credential or path mismatch")
		}
		fmt.Fprint(w, "{}")
	}))
	t.Cleanup(backend.Close)

	state := scheduler.NewDispatchState(config.Config{})
	f := &managedNodeFixture{
		t:     t,
		n:     &nodes{now: time.Now, stale: 35 * time.Second, offline: 90 * time.Second, members: map[string]member{}, revoked: map[string]bool{}, state: state, admin: admin, join: join},
		state: state,
		join:  join,
		admin: admin,
		token: token,
	}
	port := backend.Listener.Addr().(*net.TCPAddr).Port
	f.send("POST", "register", join, fmt.Sprintf(`{"id":"alpha","token":"%s","port":%d}`, token, port), 200)
	return f
}

func (f *managedNodeFixture) send(method, path, key, body string, code int) string {
	f.t.Helper()
	r := httptest.NewRequest(method, "/api/v1/nodes/"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	f.n.serve(w, r)
	if w.Code != code {
		f.t.Errorf("%s: got status %d, want %d", path, w.Code, code)
	}
	return w.Body.String()
}

func (f *managedNodeFixture) syncOnline() {
	f.t.Helper()
	row := `[{"id":"one","publicModel":"qwen","capacity":1,"port":18081}]`
	f.send("POST", "alpha/sync", f.token, row, 200)
}

func (f *managedNodeFixture) reject(kind string) {
	f.t.Helper()
	execute := func(config.Instance, string) (bool, string) {
		f.t.Fatal("unexpected execution")
		return false, ""
	}
	_, err := f.state.Dispatch(context.Background(), "test", "qwen", "", execute)
	if err == nil || err.Kind != kind {
		f.t.Fatalf("want %s, got %v", kind, err)
	}
}

func TestManagedNodeRegistrationAndProxy(t *testing.T) {
	f := newManagedNodeFixture(t)
	f.send("GET", "alpha/system", f.join, "", 401)
	f.send("GET", "alpha/system", f.admin, "", 200)
	f.send("GET", "alpha/../system", f.admin, "", 404)
}

func TestManagedNodeDrain(t *testing.T) {
	f := newManagedNodeFixture(t)
	f.syncOnline()
	_, denied := f.state.Dispatch(context.Background(), "x", "qwen", "", func(i config.Instance, model string) (bool, string) {
		if i.URL != "http://127.0.0.1:18081/v1/chat/completions" || model != "qwen" {
			t.Error(i)
		}
		response := f.send("POST", "alpha/sync", f.token, "[]", 200)
		if !strings.Contains(response, `"busy":1`) {
			t.Error("lost reservation")
		}
		return false, "completed"
	})
	if denied != nil {
		t.Fatal(denied)
	}
	if got := f.state.Observe(); len(got.BackendInstances) != 0 || len(got.Events) != 1 {
		t.Fatalf("after drain: %+v", got)
	}
	f.reject("model_not_found")
}

func TestManagedNodeModelAvailability(t *testing.T) {
	f := newManagedNodeFixture(t)
	f.syncOnline()
	f.send("POST", "alpha/sync", f.token, "[]", 200)
	f.reject("model_not_found")

	f.send("POST", "alpha/sync?unavailable=qwen", f.token, "[]", 200)
	f.reject("model_unavailable")
	f.send("POST", "alpha/sync?unavailable=bad%2Fname", f.token, "[]", 400)

	f.syncOnline()
	_, denied := f.state.Dispatch(context.Background(), "online", "qwen", "", func(config.Instance, string) (bool, string) {
		return false, "completed"
	})
	if denied != nil {
		t.Fatal(denied)
	}
}

func TestManagedNodeExpiredLeaseRelease(t *testing.T) {
	f := newManagedNodeFixture(t)
	f.syncOnline()
	_, denied := f.state.Dispatch(context.Background(), "expire", "qwen", "", func(config.Instance, string) (bool, string) {
		f.n.expire(time.Now().Add(time.Minute))
		if len(f.state.Observe().BackendInstances) != 1 {
			t.Fatal("lost live lease")
		}
		return true, "backend_error"
	})
	if denied != nil {
		t.Fatal(denied)
	}
	if len(f.state.Observe().BackendInstances) != 0 {
		t.Fatal("expired lease not released")
	}
	f.reject("model_unavailable")
}

func TestManagedNodeRenewedEndpoint(t *testing.T) {
	f := newManagedNodeFixture(t)
	f.syncOnline()
	_, denied := f.state.Dispatch(context.Background(), "renew", "qwen", "", func(config.Instance, string) (bool, string) {
		f.n.expire(time.Now().Add(time.Minute))
		f.syncOnline()
		return true, "backend_error"
	})
	if denied != nil {
		t.Fatal(denied)
	}
	got := f.state.Observe()
	if len(got.BackendInstances) != 1 || !got.BackendInstances[0].Available {
		t.Fatal("lost renewed instance")
	}

	f.n.expire(time.Now().Add(time.Minute))
	if len(f.state.Observe().BackendInstances) != 0 {
		t.Fatal("stale node still scheduled")
	}
	f.reject("model_unavailable")
}

func TestManagedNodeReregisterAndRemove(t *testing.T) {
	f := newManagedNodeFixture(t)
	f.syncOnline()
	f.n.expire(time.Now().Add(time.Minute))
	f.send("POST", "register", f.join, fmt.Sprintf(`{"id":"alpha","token":"%s","port":18080}`, f.token), 200)
	f.reject("model_unavailable")

	f.send("DELETE", "alpha", f.admin, "", 204)
	f.reject("model_not_found")
}

func TestOtherNodeStillServesModel(t *testing.T) {
	state := scheduler.NewDispatchState(config.Config{})
	state.Reconcile("a", nil, []string{"qwen"})
	state.Reconcile("b", []scheduler.Managed{{ID: "b-1", Model: "qwen", Capacity: 1}}, nil)
	_, denied := state.Dispatch(context.Background(), "healthy", "qwen", "", func(i config.Instance, _ string) (bool, string) {
		if i.ID != "b-1" {
			t.Fatal(i)
		}
		return false, "completed"
	})
	if denied != nil {
		t.Fatal(denied)
	}
}

func TestNodeHeartbeatLifecycle(t *testing.T) {
	f := newManagedNodeFixture(t)
	now := f.n.members["alpha"].Seen.Add(time.Second)
	f.n.now = func() time.Time { return now }
	f.n.stale = 12 * time.Second
	f.n.offline = 28 * time.Second
	check := func(status string, services int) {
		t.Helper()
		view, devices := f.n.observe()
		if len(devices) != 1 || devices[0].Label != "alpha" || devices[0].Heartbeat.Status != status || len(devices[0].Services) != services {
			t.Fatalf("devices: %+v", devices)
		}
		if status != "online" && len(view.BackendInstances) != 0 {
			t.Fatal("expired route")
		}
	}
	check("online", 0)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.send("POST", "alpha/heartbeat", f.token, `{"kind":"board","arch":"arm64","cpus":4,"seen":"2099-01-01T00:00:00Z"}`, 200)
		}()
	}
	wg.Wait()
	check("online", 0)
	view, devices := f.n.observe()
	d := devices[0]
	if !d.Heartbeat.Seen.Equal(now) || d.Kind != "board" || d.Heartbeat.CPUs != 4 || d.Heartbeat.Arch != "arm64" || len(view.BackendInstances) != 0 {
		t.Fatal(d)
	}
	f.syncOnline()
	now = now.Add(11 * time.Second)
	f.send("POST", "alpha/heartbeat", f.token, "{}", 400)
	f.send("POST", "alpha/sync", f.token, "invalid", 400)
	check("online", 1)
	now = now.Add(time.Second)
	check("expired", 1)
	f.reject("model_unavailable")
	now = now.Add(16 * time.Second)
	check("offline", 1)
	f.send("POST", "alpha/heartbeat", f.token, "", 200)
	check("online", 1)
	f.reject("model_unavailable")
	f.syncOnline()
	check("online", 1)
	f.send("DELETE", "alpha", f.admin, "", 204)
	if _, devices := f.n.observe(); len(devices) != 0 {
		t.Fatal("removed node retained")
	}
}
