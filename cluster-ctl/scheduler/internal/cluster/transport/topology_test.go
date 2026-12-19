package transport

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

func pinned(h http.Handler, id, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	r.Header.Set("X-Backend-Instance", id)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPinSharedModel(t *testing.T) {
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"board"},"finish_reason":"stop","index":0}]}`)
	}))
	defer board.Close()
	cfg := testConfig("http://127.0.0.1:1")
	cfg.Instances = append(cfg.Instances, config.Instance{ID: "board", URL: board.URL})
	cfg.Models[0].Backends = append(cfg.Models[0].Backends, config.ModelBackend{InstanceID: "board", BackendModel: "b"})
	h := newTestHandler(cfg, io.Discard)
	if w := pinned(h, "board", validRequestBody); w.Code != 200 || !strings.Contains(w.Body.String(), "board") {
		t.Fatal(w.Body)
	}
	if w := pinned(h, "unknown", validRequestBody); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestTopologyDiscovery(t *testing.T) {
	cfg, err := config.Load("../../../config.topology.json")
	if err != nil {
		t.Fatal(err)
	}
	var ambiguous atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"status":"ok"}`)
		case "/props":
			fmt.Fprint(w, `{"total_slots":1,"default_generation_settings":{"n_ctx":512}}`)
		case "/v1/models":
			if ambiguous.Load() {
				fmt.Fprint(w, `{"data":[{"id":"a"},{"id":"b"}]}`)
				return
			}
			fmt.Fprint(w, `{"data":[{"id":"private.gguf"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "private.gguf") {
				t.Error("missing discovered model")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"index":0,"finish_reason":"stop"}]}`)
		case "/video":
			fmt.Fprint(w, `{"streaming":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for i := range cfg.Instances {
		cfg.Instances[i].URL = server.URL + "/v1/chat/completions"
		cfg.Instances[i].HealthURL = server.URL + "/health"
	}
	cfg.Monitor.Devices[0].StreamStatusURL = server.URL + "/video"
	state := scheduler.NewDispatchState(cfg)
	registry := discovery.New(cfg, state)
	registry.ProbeOnce(context.Background())
	h := NewHandler(cfg, state, registry, runtime.NewExecutor(time.Second), nil)
	body := strings.Replace(validRequestBody, publicModel, "board-llm", 1)
	if w := pinned(h, "board-llm", body); w.Code != 200 {
		t.Fatal(w.Body)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/monitor/status", nil))
	if !strings.Contains(w.Body.String(), `"streams":{"pc":false}`) || strings.Contains(w.Body.String(), "private.gguf") || strings.Contains(w.Body.String(), server.URL) || !strings.Contains(w.Body.String(), "RK3566") {
		t.Fatal(w.Body)
	}
	ambiguous.Store(true)
	registry.ProbeOnce(context.Background())
	if w := pinned(h, "board-llm", body); w.Code != 503 {
		t.Fatal(w.Code)
	}
}
