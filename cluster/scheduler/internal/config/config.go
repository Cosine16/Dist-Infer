// Package config loads and validates the scheduler's static configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultListenAddress             = "127.0.0.1:8080"
	DefaultMaxRequestBodyBytes int64 = 1 << 20
	MaxRequestBodyBytes        int64 = 16 << 20
	maxConfigFileBytes         int64 = 1 << 20
)

const (
	DefaultExecutionTimeout       = 2 * time.Minute
	DefaultMonitorInstanceID      = "default"
	DefaultMonitorRefreshInterval = 5 * time.Second
)

// Duration is a JSON string containing a Go duration, such as "120s".
type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.New("must be a duration string")
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return errors.New("must be a valid Go duration")
	}
	d.Duration = parsed
	return nil
}

// Backend identifies one already-running OpenAI-compatible HTTP endpoint.
type Backend struct {
	URL string `json:"url"`
}

// Model maps a public cluster model ID to the model name expected by the backend.
type Model struct {
	ID           string `json:"id"`
	BackendModel string `json:"backend_model"`
}

// MonitorConfig controls the single-instance browser monitor.
type MonitorConfig struct {
	InstanceID      string   `json:"instance_id"`
	RefreshInterval Duration `json:"refresh_interval"`
}

// Config is complete after Load returns; changes require a process restart.
type Config struct {
	ListenAddress       string        `json:"listen_address"`
	MaxRequestBodyBytes int64         `json:"max_request_body_bytes"`
	ExecutionTimeout    Duration      `json:"execution_timeout"`
	Monitor             MonitorConfig `json:"monitor"`
	Backend             Backend       `json:"backend"`
	Models              []Model       `json:"models"`
}

// Load reads one JSON object, rejects unknown fields, and validates every value.
func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open configuration: %w", err)
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxConfigFileBytes+1))
	if err != nil {
		return Config{}, fmt.Errorf("read configuration: %w", err)
	}
	if int64(len(data)) > maxConfigFileBytes {
		return Config{}, errors.New("configuration exceeds 1 MiB")
	}

	cfg := Config{
		ListenAddress:       DefaultListenAddress,
		MaxRequestBodyBytes: DefaultMaxRequestBodyBytes,
		ExecutionTimeout:    Duration{Duration: DefaultExecutionTimeout},
		Monitor: MonitorConfig{
			InstanceID:      DefaultMonitorInstanceID,
			RefreshInterval: Duration{Duration: DefaultMonitorRefreshInterval},
		},
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode configuration: %w", err)
	}
	if err := requireEOF(decoder); err != nil {
		return Config{}, err
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("validate configuration: %w", err)
	}
	return cfg, nil
}

func requireEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("configuration must contain exactly one JSON object")
	}
	return nil
}

func (c Config) validate() error {
	if err := validateListenAddress(c.ListenAddress); err != nil {
		return err
	}
	if c.MaxRequestBodyBytes <= 0 || c.MaxRequestBodyBytes > MaxRequestBodyBytes {
		return fmt.Errorf("max_request_body_bytes must be between 1 and %d", MaxRequestBodyBytes)
	}
	if c.ExecutionTimeout.Duration <= 0 {
		return errors.New("execution_timeout must be positive")
	}
	if c.Monitor.InstanceID == "" || strings.TrimSpace(c.Monitor.InstanceID) != c.Monitor.InstanceID {
		return errors.New("monitor.instance_id must be non-empty and have no surrounding whitespace")
	}
	if c.Monitor.RefreshInterval.Duration <= 0 {
		return errors.New("monitor.refresh_interval must be positive")
	}
	if err := validateBackendURL(c.Backend.URL); err != nil {
		return err
	}
	if len(c.Models) == 0 {
		return errors.New("models must contain at least one model")
	}
	seen := make(map[string]struct{}, len(c.Models))
	for _, model := range c.Models {
		if model.ID == "" || strings.TrimSpace(model.ID) != model.ID {
			return errors.New("model id must be non-empty and have no surrounding whitespace")
		}
		if _, exists := seen[model.ID]; exists {
			return fmt.Errorf("duplicate model id %q", model.ID)
		}
		seen[model.ID] = struct{}{}
		if strings.TrimSpace(model.BackendModel) == "" {
			return fmt.Errorf("backend_model for model %q must be non-empty", model.ID)
		}
	}
	return nil
}

func validateListenAddress(address string) error {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("listen_address must be in host:port form")
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return errors.New("listen_address port must be between 1 and 65535")
	}
	return nil
}

func validateBackendURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Opaque != "" || parsed.Hostname() == "" {
		return errors.New("backend.url must be a valid absolute HTTP(S) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("backend.url scheme must be http or https")
	}
	// An omitted port uses the scheme default.
	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return errors.New("backend.url port must be between 1 and 65535")
		}
	}
	if parsed.User != nil {
		return errors.New("backend.url must not contain user information")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("backend.url must not contain a query or fragment")
	}
	return nil
}
