package transport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

func TestMonitorStatus(t *testing.T) {
	cfg := testConfig("http://192.0.2.10:8081/v1/chat/completions")
	handler := newTestHandler(cfg, io.Discard)
	before := time.Now().UTC()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	after := time.Now().UTC()

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", contentType)
	}
	var snapshot struct {
		InstanceID        string    `json:"instance_id"`
		Alive             bool      `json:"alive"`
		Ready             bool      `json:"ready"`
		ObservedAt        time.Time `json:"observed_at"`
		RefreshIntervalMS int64     `json:"refresh_interval_ms"`
		Configuration     struct {
			ModelCount int      `json:"model_count"`
			ModelIDs   []string `json:"model_ids"`
		} `json:"configuration"`
		BackendInstances []struct {
			InstanceID string `json:"instance_id"`
			Available  bool   `json:"available"`
		} `json:"backend_instances"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if snapshot.InstanceID != "default" || !snapshot.Alive || !snapshot.Ready {
		t.Errorf("identity and health = %#v", snapshot)
	}
	if snapshot.ObservedAt.Before(before) || snapshot.ObservedAt.After(after) {
		t.Errorf("observed_at = %v, want between %v and %v", snapshot.ObservedAt, before, after)
	}
	if snapshot.RefreshIntervalMS != 5000 {
		t.Errorf("refresh_interval_ms = %d, want 5000", snapshot.RefreshIntervalMS)
	}
	if snapshot.Configuration.ModelCount != 1 || len(snapshot.Configuration.ModelIDs) != 1 || snapshot.Configuration.ModelIDs[0] != publicModel {
		t.Errorf("configuration = %#v", snapshot.Configuration)
	}
	if len(snapshot.BackendInstances) != 1 || snapshot.BackendInstances[0].InstanceID != "default" || !snapshot.BackendInstances[0].Available {
		t.Errorf("backend_instances = %#v, want the arranged healthy default instance", snapshot.BackendInstances)
	}
	for _, forbidden := range []string{cfg.Instances[0].URL, cfg.Instances[0].HealthURL, backendModel} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("response contains private backend data %q: %s", forbidden, response.Body.String())
		}
	}
}

func TestMonitorStatusReportsBackendAvailability(t *testing.T) {
	backendA := newHealthBackend(t)
	backendB := newHealthBackend(t)
	backendB.healthStatus.Store(http.StatusServiceUnavailable)
	cfg := healthTestConfig(time.Second,
		[]config.Instance{backendA.instance("gpu-a"), backendB.instance("gpu-b")},
		singleModel(
			config.ModelBackend{InstanceID: "gpu-a", BackendModel: "model-a"},
			config.ModelBackend{InstanceID: "gpu-b", BackendModel: "model-b"},
		))
	handler, checker := newHealthHandler(cfg, io.Discard)

	read := func() map[string]bool {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
		}
		for _, forbidden := range []string{backendA.server.URL, backendB.server.URL, "/health", "model-a", "model-b"} {
			if strings.Contains(response.Body.String(), forbidden) {
				t.Errorf("status contains private backend data %q: %s", forbidden, response.Body.String())
			}
		}
		var snapshot struct {
			BackendInstances []struct {
				InstanceID string `json:"instance_id"`
				Available  bool   `json:"available"`
			} `json:"backend_instances"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
			t.Fatalf("decode status: %v", err)
		}
		availability := make(map[string]bool, len(snapshot.BackendInstances))
		for _, instance := range snapshot.BackendInstances {
			availability[instance.InstanceID] = instance.Available
		}
		if len(availability) != 2 {
			t.Fatalf("backend_instances = %#v, want both configured instances", snapshot.BackendInstances)
		}
		return availability
	}

	// Every instance starts unavailable; the status shows the gate, not
	// process health.
	for id, available := range read() {
		if available {
			t.Errorf("%s available before any health check", id)
		}
	}

	checker.ProbeOnce(context.Background())
	availability := read()
	if !availability["gpu-a"] || availability["gpu-b"] {
		t.Errorf("availability = %#v, want gpu-a healthy and gpu-b unhealthy", availability)
	}
}

func TestMonitorStatusUsesConfiguredIdentityAndRefresh(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:8081/v1/chat/completions")
	cfg.Monitor.InstanceID = "edge-scheduler-a"
	cfg.Monitor.RefreshInterval.Duration = 250 * time.Millisecond
	handler := newTestHandler(cfg, io.Discard)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	var snapshot struct {
		InstanceID        string `json:"instance_id"`
		RefreshIntervalMS int64  `json:"refresh_interval_ms"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if snapshot.InstanceID != "edge-scheduler-a" || snapshot.RefreshIntervalMS != 250 {
		t.Errorf("snapshot = %#v", snapshot)
	}
}

func TestMonitorStatusIsReadOnly(t *testing.T) {
	handler := newTestHandler(testConfig("http://127.0.0.1:8081/v1/chat/completions"), io.Discard)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/monitor/status", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST response = %d, Allow = %q", response.Code, response.Header().Get("Allow"))
	}

	request = httptest.NewRequest(http.MethodGet, "/api/v1/monitor/status?verbose=true", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Errorf("query response = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestMonitorPageServed(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:8081/v1/chat/completions")
	cfg.Monitor.RefreshInterval.Duration = 250 * time.Millisecond
	handler := newTestHandler(cfg, io.Discard)

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page response = %d, Content-Type = %q", response.Code, response.Header().Get("Content-Type"))
	}
	page := response.Body.String()
	for _, expected := range []string{
		`lang="zh-CN"`,
		`data-refresh-interval-ms="250"`,
		`type="module"`,
	} {
		if !strings.Contains(page, expected) {
			t.Errorf("page missing %q: %s", expected, page)
		}
	}

	assetPattern := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	matches := assetPattern.FindAllStringSubmatch(page, -1)
	if len(matches) == 0 {
		t.Fatalf("page has no built assets: %s", page)
	}
	scriptFound := false
	for _, match := range matches {
		request = httptest.NewRequest(http.MethodGet, match[1], nil)
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Errorf("asset %s response = %d, body = %s", match[1], response.Code, response.Body.String())
			continue
		}
		if response.Header().Get("X-Content-Type-Options") != "nosniff" || response.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("asset %s headers = %v", match[1], response.Header())
		}
		if strings.HasSuffix(match[1], ".js") {
			scriptFound = true
			contentType := response.Header().Get("Content-Type")
			if !strings.HasPrefix(contentType, "text/javascript") && !strings.HasPrefix(contentType, "application/javascript") {
				t.Errorf("script Content-Type = %q", contentType)
			}
		}
	}
	if !scriptFound {
		t.Errorf("page has no JavaScript asset: %s", page)
	}

	request = httptest.NewRequest(http.MethodGet, "/monitor.mjs", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Errorf("legacy script response = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestMonitorAssetsAreReadOnly(t *testing.T) {
	handler := newTestHandler(testConfig("http://127.0.0.1:8081/v1/chat/completions"), io.Discard)

	request := httptest.NewRequest(http.MethodPost, "/assets/app.js", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
		t.Errorf("POST response = %d, Allow = %q", response.Code, response.Header().Get("Allow"))
	}

	request = httptest.NewRequest(http.MethodGet, "/assets/app.js?version=1", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Errorf("query response = %d, body = %s", response.Code, response.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Errorf("missing asset response = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestMonitorProbeHistoryAndRecovery(t *testing.T) {
	backend := newHealthBackend(t)
	cfg := healthTestConfig(time.Second, []config.Instance{backend.instance("gpu-a")},
		singleModel(config.ModelBackend{InstanceID: "gpu-a", BackendModel: "private-model"}))
	handler, checker := newHealthHandler(cfg, io.Discard)
	for i := 0; i < 25; i++ {
		checker.ProbeOnce(context.Background())
	}
	backend.healthStatus.Store(http.StatusServiceUnavailable)
	checker.ProbeOnce(context.Background())
	checker.ProbeOnce(context.Background())
	backend.healthStatus.Store(http.StatusOK)
	checker.ProbeOnce(context.Background())
	snapshot := performMonitorStatus(t, handler)
	node := snapshot.BackendInstances[0]
	if len(node.Probes) != 24 || node.Probes[22].OK || !node.Probes[23].OK || !node.Available || node.Probing {
		t.Fatalf("unexpected heartbeat history: %+v", node)
	}
	if len(snapshot.Events) != 3 || snapshot.Events[1].Kind != "probe_failed" || snapshot.Events[2].Kind != "available" {
		t.Fatalf("expected only transitions: %+v", snapshot.Events)
	}
}
