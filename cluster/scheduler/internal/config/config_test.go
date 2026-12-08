package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const minimalConfig = `{
  "backend": {"url": "http://127.0.0.1:8081/v1/chat/completions"},
  "models": [{"id": "alias", "backend_model": "backend-name"}]
}`

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scheduler.json")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write test config: %v", err)
	}
	return path
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(writeConfig(t, minimalConfig))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddress != DefaultListenAddress {
		t.Errorf("ListenAddress = %q, want %q", cfg.ListenAddress, DefaultListenAddress)
	}
	if cfg.MaxRequestBodyBytes != DefaultMaxRequestBodyBytes {
		t.Errorf("MaxRequestBodyBytes = %d, want %d", cfg.MaxRequestBodyBytes, DefaultMaxRequestBodyBytes)
	}
	if cfg.ExecutionTimeout.Duration != DefaultExecutionTimeout {
		t.Errorf("ExecutionTimeout = %v, want %v", cfg.ExecutionTimeout.Duration, DefaultExecutionTimeout)
	}
	if len(cfg.Models) != 1 || cfg.Models[0].ID != "alias" || cfg.Models[0].BackendModel != "backend-name" {
		t.Errorf("Models = %#v, want alias mapping", cfg.Models)
	}
}

func TestLoadExplicitEthernetAddressAndLimits(t *testing.T) {
	cfg, err := Load(writeConfig(t, `{
  "listen_address": "192.168.50.2:9090",
  "max_request_body_bytes": 2048,
  "execution_timeout": "250ms",
  "backend": {"url": "http://192.168.50.3:8081/v1/chat/completions"},
  "models": [{"id": "alias", "backend_model": "backend-name"}]
}`))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ListenAddress != "192.168.50.2:9090" {
		t.Errorf("ListenAddress = %q", cfg.ListenAddress)
	}
	if cfg.MaxRequestBodyBytes != 2048 || cfg.ExecutionTimeout.Duration != 250*time.Millisecond {
		t.Errorf("limits = %d, %v", cfg.MaxRequestBodyBytes, cfg.ExecutionTimeout.Duration)
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name string
		json string
	}{
		{"unknown field", `{"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}],"unexpected":true}`},
		{"unknown nested field", `{"backend":{"url":"http://127.0.0.1:1","api_key":"secret"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"missing backend", `{"models":[{"id":"a","backend_model":"b"}]}`},
		{"backend credentials", `{"backend":{"url":"http://user:pass@127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"backend query", `{"backend":{"url":"http://127.0.0.1:1/v1/chat?secret=value"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"backend empty hostname", `{"backend":{"url":"http://:8080/v1/chat/completions"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"backend port above range", `{"backend":{"url":"http://127.0.0.1:65536/v1/chat/completions"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"backend zero port", `{"backend":{"url":"http://127.0.0.1:0/v1/chat/completions"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"empty models", `{"backend":{"url":"http://127.0.0.1:1"},"models":[]}`},
		{"duplicate model", `{"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"},{"id":"a","backend_model":"c"}]}`},
		{"blank backend model", `{"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":" "}]}`},
		{"zero body limit", `{"max_request_body_bytes":0,"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"excessive body limit", `{"max_request_body_bytes":16777217,"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"blank monitor instance", `{"monitor":{"instance_id":" "},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"monitor instance surrounding whitespace", `{"monitor":{"instance_id":" edge-a "},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"zero monitor refresh", `{"monitor":{"refresh_interval":"0s"},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"negative monitor refresh", `{"monitor":{"refresh_interval":"-1s"},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"invalid monitor refresh", `{"monitor":{"refresh_interval":"often"},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"zero timeout", `{"execution_timeout":"0s","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"invalid timeout", `{"execution_timeout":"forever","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"invalid listen address", `{"listen_address":"127.0.0.1","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"zero listen port", `{"listen_address":"127.0.0.1:0","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"trailing object", minimalConfig + `{}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, test.json)); err == nil {
				t.Fatal("Load() error = nil, want validation failure")
			}
		})
	}
}

func TestLoadMonitorConfiguration(t *testing.T) {
	defaults, err := Load(writeConfig(t, minimalConfig))
	if err != nil {
		t.Fatalf("Load() defaults error = %v", err)
	}
	if defaults.Monitor.InstanceID != DefaultMonitorInstanceID || defaults.Monitor.RefreshInterval.Duration != DefaultMonitorRefreshInterval {
		t.Errorf("Monitor defaults = %#v", defaults.Monitor)
	}

	explicit, err := Load(writeConfig(t, `{
  "monitor": {"instance_id": "edge-scheduler-a", "refresh_interval": "250ms"},
  "backend": {"url": "http://127.0.0.1:8081/v1/chat/completions"},
  "models": [{"id": "alias", "backend_model": "backend-name"}]
}`))
	if err != nil {
		t.Fatalf("Load() explicit monitor error = %v", err)
	}
	if explicit.Monitor.InstanceID != "edge-scheduler-a" || explicit.Monitor.RefreshInterval.Duration != 250*time.Millisecond {
		t.Errorf("Monitor = %#v", explicit.Monitor)
	}
}
