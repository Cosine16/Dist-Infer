package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const minimalConfig = `{
  "backend": {"url": "http://127.0.0.1:8081/v1/chat/completions"},
  "models": [{"id": "alias", "backend_model": "backend-name"}]
}`

const minimalCanonicalConfig = `{
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions"}],
  "models": [{"id": "alias", "backends": [{"instance_id": "gpu-a", "backend_model": "backend-name"}]}]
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
	if cfg.HealthCheckInterval.Duration != DefaultHealthCheckInterval || cfg.HealthCheckTimeout.Duration != DefaultHealthCheckTimeout {
		t.Errorf("health check defaults = %v, %v", cfg.HealthCheckInterval.Duration, cfg.HealthCheckTimeout.Duration)
	}
	if len(cfg.Instances) != 1 {
		t.Fatalf("Instances = %#v, want one legacy instance", cfg.Instances)
	}
	instance := cfg.Instances[0]
	if instance.ID != DefaultBackendInstanceID || instance.URL != "http://127.0.0.1:8081/v1/chat/completions" {
		t.Errorf("legacy instance = %#v", instance)
	}
	if instance.HealthURL != "http://127.0.0.1:8081/health" {
		t.Errorf("legacy HealthURL = %q, want default /health on the backend origin", instance.HealthURL)
	}
	if len(cfg.Models) != 1 || cfg.Models[0].ID != "alias" {
		t.Fatalf("Models = %#v, want alias mapping", cfg.Models)
	}
	mappings := cfg.Models[0].Backends
	if len(mappings) != 1 || mappings[0].InstanceID != DefaultBackendInstanceID || mappings[0].BackendModel != "backend-name" {
		t.Errorf("legacy model mappings = %#v, want one mapping to the default instance", mappings)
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

func TestLoadCanonicalBackends(t *testing.T) {
	cfg, err := Load(writeConfig(t, `{
  "health_check_interval": "250ms",
  "health_check_timeout": "2s",
  "backends": [
    {"id": "gpu-a", "url": "http://192.168.50.10:8081/v1/chat/completions"},
    {"id": "gpu-b", "url": "https://192.168.50.11:8443/v1/chat/completions", "health_path": "/api/healthz"}
  ],
  "models": [
    {"id": "alias", "backends": [
      {"instance_id": "gpu-b", "backend_model": "model-b"},
      {"instance_id": "gpu-a", "backend_model": "model-a"}
    ]}
  ]
}`))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HealthCheckInterval.Duration != 250*time.Millisecond || cfg.HealthCheckTimeout.Duration != 2*time.Second {
		t.Errorf("health check durations = %v, %v", cfg.HealthCheckInterval.Duration, cfg.HealthCheckTimeout.Duration)
	}
	if len(cfg.Instances) != 2 {
		t.Fatalf("Instances = %#v, want two instances", cfg.Instances)
	}
	if cfg.Instances[0].ID != "gpu-a" || cfg.Instances[0].HealthURL != "http://192.168.50.10:8081/health" {
		t.Errorf("Instances[0] = %#v, want default health path on the instance origin", cfg.Instances[0])
	}
	if cfg.Instances[1].ID != "gpu-b" || cfg.Instances[1].HealthURL != "https://192.168.50.11:8443/api/healthz" {
		t.Errorf("Instances[1] = %#v, want configured health path on the instance origin", cfg.Instances[1])
	}
	if len(cfg.Models) != 1 {
		t.Fatalf("Models = %#v", cfg.Models)
	}
	mappings := cfg.Models[0].Backends
	if len(mappings) != 2 || mappings[0].InstanceID != "gpu-b" || mappings[0].BackendModel != "model-b" ||
		mappings[1].InstanceID != "gpu-a" || mappings[1].BackendModel != "model-a" {
		t.Errorf("model mappings = %#v, want configured selection order preserved", mappings)
	}
}

func TestLoadHealthPathKeepsEncodedSegments(t *testing.T) {
	// Both forms accept health_path; a valid percent-encoded segment must be
	// sent exactly once, never double-escaped into %2520.
	canonical, err := Load(writeConfig(t, `{
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions", "health_path": "/live%20a"}],
  "models": [{"id": "alias", "backends": [{"instance_id": "gpu-a", "backend_model": "backend-name"}]}]
}`))
	if err != nil {
		t.Fatalf("Load() canonical error = %v", err)
	}
	if got := canonical.Instances[0].HealthURL; got != "http://127.0.0.1:8081/live%20a" {
		t.Errorf("canonical HealthURL = %q, want the encoded segment sent once", got)
	}

	legacy, err := Load(writeConfig(t, `{
  "backend": {"url": "http://127.0.0.1:8081/v1/chat/completions", "health_path": "/live%20a"},
  "models": [{"id": "alias", "backend_model": "backend-name"}]
}`))
	if err != nil {
		t.Fatalf("Load() legacy error = %v", err)
	}
	if got := legacy.Instances[0].HealthURL; got != "http://127.0.0.1:8081/live%20a" {
		t.Errorf("legacy HealthURL = %q, want the encoded segment sent once", got)
	}
	if legacy.Instances[0].ID != DefaultBackendInstanceID {
		t.Errorf("legacy instance ID = %q, want %q", legacy.Instances[0].ID, DefaultBackendInstanceID)
	}
}

func TestLoadAcceptsSafeInstanceIDLabels(t *testing.T) {
	cfg, err := Load(writeConfig(t, `{
  "backends": [{"id": "gpu.a_1-x", "url": "http://127.0.0.1:8081/v1/chat/completions"}],
  "models": [{"id": "alias", "backends": [{"instance_id": "gpu.a_1-x", "backend_model": "backend-name"}]}]
}`))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Instances[0].ID != "gpu.a_1-x" {
		t.Errorf("instance ID = %q, want gpu.a_1-x", cfg.Instances[0].ID)
	}
}

func TestLoadValidationErrorsDoNotEchoEndpointValues(t *testing.T) {
	_, err := Load(writeConfig(t, `{
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions", "health_path": "/bad%zz"}],
  "models": [{"id": "alias", "backends": [{"instance_id": "gpu-a", "backend_model": "backend-name"}]}]
}`))
	if err == nil {
		t.Fatal("Load() error = nil, want health_path rejection")
	}
	for _, forbidden := range []string{"%zz", "/bad", "127.0.0.1"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Errorf("health_path error echoes endpoint value %q: %v", forbidden, err)
		}
	}

	// An unknown mapping reference may be an arbitrary user-supplied string;
	// the error must not present it as if it were a configured instance.
	_, err = Load(writeConfig(t, `{
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions"}],
  "models": [{"id": "alias", "backends": [{"instance_id": "http://evil.example/x", "backend_model": "backend-name"}]}]
}`))
	if err == nil {
		t.Fatal("Load() error = nil, want unknown instance rejection")
	}
	if strings.Contains(err.Error(), "evil.example") {
		t.Errorf("unknown instance error echoes the user-supplied reference: %v", err)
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
		{"backend empty query marker", `{"backend":{"url":"http://127.0.0.1:1/v1/chat?"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"backend empty fragment marker", `{"backend":{"url":"http://127.0.0.1:1/v1/chat#"},"models":[{"id":"a","backend_model":"b"}]}`},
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
		{"invalid heartbeat order", `{"monitor":{"heartbeat_expiry":"1m","heartbeat_offline":"1m"},"managed_only":true}`},
		{"zero heartbeat expiry", `{"monitor":{"heartbeat_expiry":"0s"},"managed_only":true}`},
		{"zero monitor refresh", `{"monitor":{"refresh_interval":"0s"},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"negative monitor refresh", `{"monitor":{"refresh_interval":"-1s"},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"invalid monitor refresh", `{"monitor":{"refresh_interval":"often"},"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"zero timeout", `{"execution_timeout":"0s","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"invalid timeout", `{"execution_timeout":"forever","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"invalid listen address", `{"listen_address":"127.0.0.1","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"zero listen port", `{"listen_address":"127.0.0.1:0","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"trailing object", minimalConfig + `{}`},
		{"legacy health path query", `{"backend":{"url":"http://127.0.0.1:1","health_path":"/health?full=1"},"models":[{"id":"a","backend_model":"b"}]}`},
		{"legacy null health path", `{"backend":{"url":"http://127.0.0.1:1","health_path":null},"models":[{"id":"a","backend_model":"b"}]}`},
		{"legacy invalid health path escape", `{"backend":{"url":"http://127.0.0.1:1","health_path":"/live%zz"},"models":[{"id":"a","backend_model":"b"}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, test.json)); err == nil {
				t.Fatal("Load() error = nil, want validation failure")
			}
		})
	}
}

func TestLoadRejectsMixedBackendForms(t *testing.T) {
	tests := []struct {
		name string
		json string
	}{
		{"legacy and canonical", `{"backend":{"url":"http://127.0.0.1:1"},"backends":[{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m","backend_model":"b"}]}`},
		{"null legacy with canonical", `{"backend":null,"backends":[{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"legacy with null canonical", `{"backend":{"url":"http://127.0.0.1:1"},"backends":null,"models":[{"id":"m","backend_model":"b"}]}`},
		{"legacy with empty canonical", `{"backend":{"url":"http://127.0.0.1:1"},"backends":[],"models":[{"id":"m","backend_model":"b"}]}`},
		{"legacy backend with canonical model", `{"backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"m","backends":[{"instance_id":"default","backend_model":"b"}]}]}`},
		{"canonical backends with legacy model", `{"backends":[{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m","backend_model":"b"}]}`},
		{"model with both forms", `{"backends":[{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m","backend_model":"b","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"model with null legacy and canonical", `{"backends":[{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m","backend_model":null,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"model with neither form", `{"backends":[{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m"}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, test.json)); err == nil {
				t.Fatal("Load() error = nil, want mixed-form rejection")
			}
		})
	}
}

func TestLoadRejectsInvalidCanonicalConfiguration(t *testing.T) {
	tests := []struct {
		name string
		json string
	}{
		{"unknown instance field", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","api_key":"s"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"empty instance id", `{"backends":[{"id":"","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"instance id surrounding whitespace", `{"backends":[{"id":" a ","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"duplicate instance id", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"},{"id":"a","url":"http://127.0.0.1:2"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"empty backends", `{"backends":[],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"null backends", `{"backends":null,"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"instance credentials", `{"backends":[{"id":"a","url":"http://user:pass@127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"instance url query marker", `{"backends":[{"id":"a","url":"http://127.0.0.1:1/v1/chat?"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"instance url fragment marker", `{"backends":[{"id":"a","url":"http://127.0.0.1:1/v1/chat#"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"instance url bad scheme", `{"backends":[{"id":"a","url":"ftp://127.0.0.1:1/x"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"relative health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"health"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"empty health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":""}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"protocol relative health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"//evil.example/health"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"absolute health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"http://evil.example/health"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"health path query", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"/health?full=1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"health path empty query marker", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"/health?"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"health path empty fragment marker", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"/health#"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"invalid health path escape", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"/live%zz"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"raw backslash health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"/live\\a"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"encoded backslash health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":"/live%5Ca"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"null health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":null}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"non-string health path", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","health_path":5}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"instance id with slash", `{"backends":[{"id":"gpu/a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"gpu/a","backend_model":"b"}]}]}`},
		{"instance id with space", `{"backends":[{"id":"gpu a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"gpu a","backend_model":"b"}]}]}`},
		{"dot-only instance id", `{"backends":[{"id":"..","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"..","backend_model":"b"}]}]}`},
		{"instance id with control character", `{"backends":[{"id":"gpu\u0007a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"gpu\u0007a","backend_model":"b"}]}]}`},
		{"unknown instance reference", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"missing","backend_model":"b"}]}]}`},
		{"duplicate model mapping", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"},{"instance_id":"a","backend_model":"c"}]}]}`},
		{"empty model backends", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[]}]}`},
		{"null model backends", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":null}]}`},
		{"blank mapping backend model", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":" "}]}]}`},
		{"unknown mapping field", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b","weight":1}]}]}`},
		{"zero health check interval", `{"health_check_interval":"0s","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"negative health check interval", `{"health_check_interval":"-1s","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"invalid health check interval", `{"health_check_interval":"often","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"zero health check timeout", `{"health_check_timeout":"0s","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"invalid health check timeout", `{"health_check_timeout":"soon","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, test.json)); err == nil {
				t.Fatal("Load() error = nil, want validation failure")
			}
		})
	}
}

func TestLoadCanonicalSharesInstanceAcrossModels(t *testing.T) {
	cfg, err := Load(writeConfig(t, `{
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions"}],
  "models": [
    {"id": "one", "backends": [{"instance_id": "gpu-a", "backend_model": "model-one"}]},
    {"id": "two", "backends": [{"instance_id": "gpu-a", "backend_model": "model-two"}]}
  ]
}`))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(cfg.Instances) != 1 || len(cfg.Models) != 2 {
		t.Fatalf("Instances = %#v, Models = %#v", cfg.Instances, cfg.Models)
	}
	for _, model := range cfg.Models {
		if len(model.Backends) != 1 || model.Backends[0].InstanceID != "gpu-a" {
			t.Errorf("model %q mappings = %#v, want the shared instance", model.ID, model.Backends)
		}
	}
}

func TestLoadExampleConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "config.example.json"))
	if err != nil {
		t.Fatalf("Load() example error = %v", err)
	}
	if len(cfg.Instances) == 0 || len(cfg.Models) == 0 {
		t.Errorf("example must configure at least one instance and one model: %#v", cfg)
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

	if defaults.Monitor.HeartbeatExpiry.Duration != 35*time.Second || defaults.Monitor.HeartbeatOffline.Duration != 90*time.Second {
		t.Fatal(defaults.Monitor)
	}
	explicit, err := Load(writeConfig(t, `{
  "monitor": {"instance_id": "edge-scheduler-a", "refresh_interval": "250ms",
              "heartbeat_expiry":"12s","heartbeat_offline":"28s"},
  "backend": {"url": "http://127.0.0.1:8081/v1/chat/completions"},
  "models": [{"id": "alias", "backend_model": "backend-name"}]
}`))
	if err != nil {
		t.Fatalf("Load() explicit monitor error = %v", err)
	}
	if explicit.Monitor.HeartbeatExpiry.Duration != 12*time.Second || explicit.Monitor.HeartbeatOffline.Duration != 28*time.Second {
		t.Fatal(explicit.Monitor)
	}
	if explicit.Monitor.InstanceID != "edge-scheduler-a" || explicit.Monitor.RefreshInterval.Duration != 250*time.Millisecond {
		t.Errorf("Monitor = %#v", explicit.Monitor)
	}
}

func TestLoadQueueAndCapacityDefaults(t *testing.T) {
	legacy, err := Load(writeConfig(t, minimalConfig))
	if err != nil {
		t.Fatalf("Load() legacy error = %v", err)
	}
	if legacy.Models[0].QueueCapacity != DefaultQueueCapacity || legacy.Models[0].QueueTimeout.Duration != DefaultQueueTimeout {
		t.Errorf("legacy queue defaults = %d, %v", legacy.Models[0].QueueCapacity, legacy.Models[0].QueueTimeout.Duration)
	}
	if legacy.ShutdownTimeout.Duration != DefaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %v, want %v", legacy.ShutdownTimeout.Duration, DefaultShutdownTimeout)
	}
	if legacy.Instances[0].MaxConcurrency != DefaultMaxConcurrency {
		t.Errorf("MaxConcurrency = %d, want %d", legacy.Instances[0].MaxConcurrency, DefaultMaxConcurrency)
	}

	canonical, err := Load(writeConfig(t, `{
  "shutdown_timeout": "3s",
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions", "max_concurrency": 4}],
  "models": [{"id": "alias", "queue_capacity": 3, "queue_timeout": "250ms", "backends": [{"instance_id": "gpu-a", "backend_model": "backend-name"}]}]
}`))
	if err != nil {
		t.Fatalf("Load() canonical error = %v", err)
	}
	if canonical.ShutdownTimeout.Duration != 3*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 3s", canonical.ShutdownTimeout.Duration)
	}
	if canonical.Instances[0].MaxConcurrency != 4 {
		t.Errorf("MaxConcurrency = %d, want 4", canonical.Instances[0].MaxConcurrency)
	}
	if canonical.Models[0].QueueCapacity != 3 || canonical.Models[0].QueueTimeout.Duration != 250*time.Millisecond {
		t.Errorf("queue settings = %d, %v", canonical.Models[0].QueueCapacity, canonical.Models[0].QueueTimeout.Duration)
	}
}

func TestLoadAcceptsLargePositiveLimits(t *testing.T) {
	// Positive-only validation: no arbitrary caps on capacities or durations
	// beyond the overflow rule checked separately.
	cfg, err := Load(writeConfig(t, `{
  "execution_timeout": "2000h",
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions", "max_concurrency": 4096}],
  "models": [{"id": "alias", "queue_capacity": 5000, "queue_timeout": "1h", "backends": [{"instance_id": "gpu-a", "backend_model": "backend-name"}]}]
}`))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Models[0].QueueCapacity != 5000 || cfg.Instances[0].MaxConcurrency != 4096 {
		t.Errorf("limits = %d, %d", cfg.Models[0].QueueCapacity, cfg.Instances[0].MaxConcurrency)
	}
}

func TestLoadRejectsQueueAndCapacityViolations(t *testing.T) {
	tests := []struct {
		name string
		json string
	}{
		{"zero queue capacity", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_capacity":0,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"negative queue capacity", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_capacity":-1,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"null queue capacity", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_capacity":null,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"string queue capacity", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_capacity":"4","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"fractional queue capacity", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_capacity":2.5,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"zero queue timeout", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_timeout":"0s","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"negative queue timeout", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_timeout":"-1s","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"null queue timeout", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_timeout":null,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"numeric queue timeout", `{"backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_timeout":5,"backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"top-level queue timeout", `{"queue_timeout":"5s","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"zero shutdown timeout", `{"shutdown_timeout":"0s","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"m","backend_model":"b"}]}`},
		{"invalid shutdown timeout", `{"shutdown_timeout":"later","backend":{"url":"http://127.0.0.1:1"},"models":[{"id":"m","backend_model":"b"}]}`},
		{"zero max concurrency", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","max_concurrency":0}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"negative max concurrency", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","max_concurrency":-2}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"null max concurrency", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","max_concurrency":null}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"string max concurrency", `{"backends":[{"id":"a","url":"http://127.0.0.1:1","max_concurrency":"2"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"duplicate chat url", `{"backends":[{"id":"a","url":"http://127.0.0.1:1/v1/chat/completions"},{"id":"b","url":"http://127.0.0.1:1/v1/chat/completions"}],"models":[{"id":"m","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
		{"write timeout overflow", `{"execution_timeout":"2562047h47m16s","backends":[{"id":"a","url":"http://127.0.0.1:1"}],"models":[{"id":"m","queue_timeout":"1s","backends":[{"instance_id":"a","backend_model":"b"}]}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(writeConfig(t, test.json)); err == nil {
				t.Fatal("Load() error = nil, want validation failure")
			}
		})
	}
}

func TestLoadRejectsDuplicateLegacyAndCanonicalChatURLs(t *testing.T) {
	// The legacy form has a single backend by construction; the canonical
	// form must reject an exact duplicate chat URL instead of granting a
	// copied endpoint its own capacity allocation.
	_, err := Load(writeConfig(t, `{
  "backends": [
    {"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions"},
    {"id": "gpu-b", "url": "http://127.0.0.1:8081/v1/chat/completions"}
  ],
  "models": [{"id": "m", "backends": [{"instance_id": "gpu-a", "backend_model": "b"}, {"instance_id": "gpu-b", "backend_model": "b"}]}]
}`))
	if err == nil {
		t.Fatal("Load() error = nil, want duplicate chat URL rejection")
	}
	if strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("duplicate URL error echoes the endpoint value: %v", err)
	}
}

func TestServerWriteTimeout(t *testing.T) {
	cfg, err := Load(writeConfig(t, `{
  "execution_timeout": "30s",
  "backends": [{"id": "gpu-a", "url": "http://127.0.0.1:8081/v1/chat/completions"}],
  "models": [
    {"id": "one", "queue_timeout": "10s", "backends": [{"instance_id": "gpu-a", "backend_model": "b"}]},
    {"id": "two", "queue_timeout": "45s", "backends": [{"instance_id": "gpu-a", "backend_model": "b"}]}
  ]
}`))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got, want := cfg.ServerWriteTimeout(), 45*time.Second+30*time.Second+ServerWriteTimeoutSlack; got != want {
		t.Errorf("ServerWriteTimeout() = %v, want %v", got, want)
	}
}
