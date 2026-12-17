package discovery_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

type observer func(string, bool, string)

func (o observer) ObserveProbe(_ context.Context, id string, check func() (bool, string)) {
	ok, model := check()
	o(id, ok, model)
}

func TestRegistrationAndDiscovery(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, `{"status":"ok"}`)
		case "/props":
			fmt.Fprint(w, `{"total_slots":1,"default_generation_settings":{"n_ctx":512}}`)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"private-model"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg, err := config.Load("../../../config.topology.json")
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.Instances {
		cfg.Instances[i].URL = server.URL + "/v1/chat/completions"
		cfg.Instances[i].HealthURL = server.URL + "/health"
	}
	found := map[string]string{}
	registry := discovery.New(cfg, observer(func(id string, ok bool, model string) {
		if ok {
			found[id] = model
		}
	}))
	first := registry.Snapshot()
	if requests.Load() != 0 || len(first.Devices) != 2 || first.Devices[1].Parent != first.Devices[0].ID {
		t.Fatalf("initial registration: %+v", first)
	}
	first.Devices[1].Tags[0] = "changed"
	first.Devices[1].Services[0].Models[0] = "changed"
	registry.ProbeOnce(context.Background())
	if found["board-llm"] != "private-model" || found["local-llm"] != "private-model" {
		t.Fatal(found)
	}
	data, err := json.Marshal(registry.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-model", server.URL, "changed"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("unsafe snapshot: %s", data)
		}
	}
}

func TestLegacyRegistration(t *testing.T) {
	cfg, err := config.Load("../../../config.example.json")
	if err != nil {
		t.Fatal(err)
	}
	devices := discovery.New(cfg, observer(func(string, bool, string) {})).Snapshot().Devices
	if len(devices) != 1 || devices[0].ID != cfg.Instances[0].ID || devices[0].Services[0].Models[0] != cfg.Models[0].ID {
		t.Fatal(devices)
	}
}

func TestStreamObservationAndCancellation(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"streaming":false}`)
		case 2:
			http.Error(w, "offline", 503)
		case 3:
			fmt.Fprint(w, `{"streaming":true}`)
		default:
			close(started)
			<-r.Context().Done()
		}
	}))
	defer server.Close()
	cfg := config.Config{
		HealthCheckInterval: config.Duration{Duration: time.Hour},
		HealthCheckTimeout:  config.Duration{Duration: 5 * time.Second},
		Monitor:             config.MonitorConfig{Devices: []config.Device{{ID: "cam", Kind: "board", Label: "Camera", StreamStatusURL: server.URL}}},
	}
	registry := discovery.New(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry.ProbeOnce(ctx)
	idle := registry.Snapshot().Streams["cam"]
	if idle == nil || *idle {
		t.Fatal("expected idle")
	}
	*idle = true
	if *registry.Snapshot().Streams["cam"] {
		t.Fatal("snapshot modified registry")
	}
	registry.ProbeOnce(ctx)
	if registry.Snapshot().Streams["cam"] != nil {
		t.Fatal("missing telemetry should be unknown")
	}
	registry.ProbeOnce(ctx)
	done := make(chan struct{})
	go func() { registry.Run(ctx); close(done) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("workers did not stop")
	}
	if v := registry.Snapshot().Streams["cam"]; v == nil || !*v {
		t.Fatal("cancellation lost last successful reading")
	}
}
