package transport

import (
	"context"
	"fmt"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestManagedNode(t *testing.T) {
	join, admin, token := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	back := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/api/v1/system" {
			t.Error("credential or path mismatch")
		}
		fmt.Fprint(w, "{}")
	}))
	defer back.Close()
	state := scheduler.NewDispatchState(config.Config{})
	n := nodes{members: map[string]member{}, revoked: map[string]bool{}, state: state, admin: admin, join: join}
	send := func(method, path, key, body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/nodes/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		n.serve(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	send("POST", "register", join, fmt.Sprintf(`{"id":"alpha","token":"%s","port":%d}`, token, back.Listener.Addr().(*net.TCPAddr).Port), 200)
	send("GET", "alpha/system", join, "", 401)
	send("GET", "alpha/system", admin, "", 200)
	send("GET", "alpha/../system", admin, "", 404)
	row := `[{"id":"one","publicModel":"qwen","capacity":1,"port":18081}]`
	send("POST", "alpha/sync", token, row, 200)
	_, denied := state.Dispatch(context.Background(), "x", "qwen", "", func(i config.Instance, model string) (bool, string) {
		if i.URL != "http://127.0.0.1:18081/v1/chat/completions" || model != "qwen" {
			t.Error(i)
		}
		if !strings.Contains(send("POST", "alpha/sync", token, "[]", 200), `"busy":1`) {
			t.Error("lost reservation")
		}
		return false, "completed"
	})
	if denied != nil {
		t.Fatal(denied)
	}
	send("POST", "alpha/sync", token, row, 200)
	n.expire(time.Now().Add(time.Minute))
	if len(state.Observe().BackendInstances) != 0 {
		t.Fatal("stale node still scheduled")
	}
}
