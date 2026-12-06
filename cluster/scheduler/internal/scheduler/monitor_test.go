package scheduler

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
	for _, forbidden := range []string{cfg.Backend.URL, backendModel} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Errorf("response contains private backend data %q: %s", forbidden, response.Body.String())
		}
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
	for _, expected := range []string{
		`lang="zh-CN"`,
		`data-monitor`,
		`data-refresh-interval-ms="250"`,
		`data-field="state"`,
		`data-field="notice"`,
		`data-field="last-success"`,
		`type="module" src="/monitor.mjs"`,
	} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("page missing %q: %s", expected, response.Body.String())
		}
	}

	request = httptest.NewRequest(http.MethodGet, "/monitor.mjs", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("script response = %d, Content-Type = %q", response.Code, response.Header().Get("Content-Type"))
	}
	if !strings.Contains(response.Body.String(), "startMonitor") {
		t.Errorf("script does not contain monitor entry point")
	}
}
