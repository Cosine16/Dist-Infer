package manager

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test executable stands in for the external llama-server process.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--model" {
		switch os.Getenv("DIST_INFER_TEST_CHILD") {
		case "truncated":
			fmt.Fprintln(os.Stderr, "private-path.gguf: tensor data is not within the file bounds, model is corrupted or incomplete")
			os.Exit(1)
		case "serve":
			idx := slices.Index(os.Args, "--port")
			if idx < 0 || idx+1 == len(os.Args) {
				os.Exit(2)
			}
			mux := http.NewServeMux()
			server := http.Server{Addr: "127.0.0.1:" + os.Args[idx+1], Handler: mux, ReadHeaderTimeout: time.Second}
			mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"status":"ok"}`)
			})
			mux.HandleFunc("POST /crash", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "0")
				w.WriteHeader(http.StatusAccepted)
				w.(http.Flusher).Flush()
				go server.Shutdown(context.Background())
			})
			server.ListenAndServe()
			os.Exit(2)
		}
	}
	os.Exit(m.Run())
}

func startTestInstance(t *testing.T, mode string) (http.Handler, string, string, int) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.LlamaServer, err = os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIST_INFER_TEST_CHILD", mode)
	ctx, cancel := context.WithCancel(context.Background())
	manager, err := Open(ctx, dir, cfg)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	t.Cleanup(cancel)
	h := manager.Handler("test")
	if err := os.WriteFile(filepath.Join(dir, "models", "bad.gguf"), []byte("GGUF\x03\x00\x00\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	model := managerRequest(t, h, "POST", "models/import", `{"file":"bad.gguf"}`, 200)
	profile := fmt.Sprintf(`{
 "modelId":%q, "runtime":"llamacpp", "name":"cpu",
 "startup":{"contextSize":2048,"parallel":1,"threads":2,
            "batchSize":128,"cacheTypeK":"f16","cacheTypeV":"f16"},
 "sampling":{"maxTokens":32}
}`, model["id"])
	p := managerRequest(t, h, "POST", "profiles", profile, 200)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	i := managerRequest(t, h, "POST", "instances", fmt.Sprintf(`{"profileId":%q,"publicModel":"chat","port":%d}`, p["id"], port), 200)
	path := "instances/" + i["id"].(string)
	job := managerRequest(t, h, "POST", path+"/start?force=true", "{}", 202)
	return h, path, "tasks/" + job["id"].(string), port
}

func TestManagerTaskTruncatedModel(t *testing.T) {
	h, path, taskPath, _ := startTestInstance(t, "truncated")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		task := managerRequest(t, h, "GET", taskPath, "", 200)
		if task["status"] == "failed" {
			msg := fmt.Sprint(task["error"])
			if !strings.Contains(msg, "checksum") || strings.Contains(msg, "private-path") {
				t.Fatalf("unsafe or missing diagnostic: %s", msg)
			}
			if managerRequest(t, h, "GET", path, "", 200)["status"] != "failed" {
				t.Fatal("instance still active")
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("startup failure was not reported")
}

func TestManagerRestartsCrashedInstanceAndStopsOnDemand(t *testing.T) {
	h, path, taskPath, port := startTestInstance(t, "serve")
	wait := func(resource, want string) {
		t.Helper()
		var got any
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			got = managerRequest(t, h, "GET", resource, "", 200)["status"]
			if got == want {
				return
			}
			if got == "failed" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s status = %v, want %s", resource, got, want)
	}
	wait(taskPath, "completed")
	wait(path, "running")
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/crash", port), "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatal(resp.Status)
	}
	wait(path, "starting")
	wait(path, "running")
	stop := managerRequest(t, h, "POST", path+"/stop", "{}", 202)
	wait("tasks/"+stop["id"].(string), "completed")
	wait(path, "stopped")
	if got := managerRequest(t, h, "GET", path, "", 200)["desired"]; got != false {
		t.Fatalf("desired = %v after stop", got)
	}
}
