package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func managerRequest(t *testing.T, handler http.Handler, method, path, body string, status int) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test")
	handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got status %d, want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("%s %s: invalid JSON response: %v", method, path, err)
	}
	return result
}

func TestLifecycle(t *testing.T) {
	dir := t.TempDir()
	c, e := Init(dir)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, e := Open(ctx, dir, c)
	if e != nil {
		t.Fatal(e)
	}
	handler := m.Handler("test")
	call := func(method, path, body string, code int) map[string]any {
		t.Helper()
		return managerRequest(t, handler, method, path, body, code)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/system", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	call("POST", "models/import", `{"file":"../outside.gguf"}`, 400)
	call("POST", "downloads", `{"source":"hf","repo":"org/..","file":"a.gguf"}`, 400)
	if e = os.WriteFile(m.modelPath("a.gguf"), []byte("GGUF\x03\x00\x00\x00"), 0600); e != nil {
		t.Fatal(e)
	}
	id := call("POST", "models/import", `{"file":"a.gguf"}`, 200)["id"].(string)
	profile := call("POST", "profiles", `{"modelId":"`+id+`","runtime":"llamacpp","name":"test","startup":{"contextSize":2048,"parallel":1,"threads":2,"batchSize":128,"cacheTypeK":"f16","cacheTypeV":"f16"},"sampling":{"maxTokens":32}}`, 200)["id"].(string)
	call("PATCH", "profiles/"+profile, `{"startup":{"parallel":0}}`, 400)
	call("DELETE", "models/"+id, "", 409)
	call("PATCH", "profiles/"+profile, "null", 400)
	call("POST", "instances", `{"profileId":"`+profile+`","publicModel":"chat;echo"}`, 400)
	input := `{"profileId":"` + profile + `","publicModel":"chat","port":18443}`
	i := call("POST", "instances", input, 200)["id"].(string)
	call("POST", "instances", input, 409)
	call("DELETE", "profiles/"+profile, "", 409)
	m.Close()
	m, e = Open(ctx, dir, c)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	handler = m.Handler("test")
	call("GET", "instances/"+i, "", 200)
	call("DELETE", "instances/"+i, "", 200)
	call("DELETE", "profiles/"+profile, "", 200)
	call("DELETE", "models/"+id, "", 200)
}
func TestFitBridge(t *testing.T) {
	fit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models/top" || r.URL.Query().Get("force_runtime") != "llamacpp" || r.Header.Get("Authorization") != "" {
			t.Error("wrong bridge request")
		}
		fmt.Fprint(w, `{"models":[{"name":"org/model","best_quant":"Q4_K_M"}]}`)
	}))
	defer fit.Close()
	m := Manager{cfg: Config{FitPort: fit.Listener.Addr().(*net.TCPAddr).Port}}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/catalog/recommendations", nil)
	r.Header.Set("Authorization", "Bearer x")
	m.Handler("x").ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "b3JnL21vZGVs") {
		t.Fatal(w.Body.String())
	}
}
func TestResume(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=4-" {
			t.Error("range not requested")
		}
		w.Header().Set("Content-Range", "bytes 4-7/8")
		w.WriteHeader(206)
		w.Write([]byte{3, 0, 0, 0})
	}))
	defer server.Close()
	dir := t.TempDir()
	c, _ := Init(dir)
	m, e := Open(context.Background(), dir, c)
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	task := Task{Id: ID(), File: "model.gguf"}
	m.Tasks[task.Id] = task
	if e = os.WriteFile(filepath.Join(dir, "downloads", task.Id), []byte("GGUF"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if e = m.fetch(ctx, task, server.URL); e != nil || len(m.Models) != 1 {
		t.Fatal(e)
	}
}

func TestStartupDiagnostics(t *testing.T) {
	var d startupDiagnostics
	fmt.Fprint(&d, "private/path.gguf: token=secret")
	if got := d.earlyExitFailure().Error(); got != "llama-server exited before becoming healthy" {
		t.Fatal(got)
	}
	if got := d.startupTimeoutFailure().Error(); !strings.Contains(got, "timed out") {
		t.Fatal(got)
	}
	fmt.Fprint(&d, strings.Repeat("x", 100000), "tensor data is not within the file")
	fmt.Fprint(&d, " bounds, private/path.gguf")
	if got := d.earlyExitFailure().Error(); !strings.Contains(got, "checksum") || strings.Contains(got, "private") {
		t.Fatal(got)
	}
	var healthy startupDiagnostics
	healthy.ready.Store(true)
	fmt.Fprint(&healthy, "model is corrupted or incomplete")
	if healthy.corrupt {
		t.Fatal("read post-start diagnostics")
	}
}

func TestUnavailableInventory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sync") {
			if got := r.URL.Query()["unavailable"]; len(got) != 1 || got[0] != "recovering" {
				t.Errorf("inventory %v", got)
			}
		}
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	m := Manager{ctx: context.Background(), joined: true, cfg: Config{Server: server.URL, Id: "test"}}
	m.Instances = map[string]Instance{
		"a": {PublicModel: "recovering", Schedulable: true, Desired: true, Status: "starting"},
		"b": {PublicModel: "removed", Schedulable: true, Status: "stopped"},
		"c": {PublicModel: "private", Desired: true, Status: "running"},
	}
	if !m.syncNode() {
		t.Fatal("sync failed")
	}
}

func TestManagerHeartbeatOnJoin(t *testing.T) {
	reports := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/nodes/edge/heartbeat" {
			var report struct {
				Kind, Arch string
				CPUs       int
			}
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil || report.Arch != runtime.GOARCH || report.CPUs != runtime.NumCPU() {
				t.Errorf("invalid report: %+v, %v", report, err)
			}
			reports <- report.Kind
		}
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	m := Manager{ctx: context.Background(), cfg: Config{Server: server.URL, Id: "edge", DeviceKind: "board", Listen: "127.0.0.1:18080"}}
	for i := 0; i < 2; i++ {
		if !m.syncNode() {
			t.Fatal("sync failed")
		}
		select {
		case kind := <-reports:
			if kind != "board" {
				t.Fatal(kind)
			}
		default:
			t.Fatal("missing heartbeat")
		}
	}
}
