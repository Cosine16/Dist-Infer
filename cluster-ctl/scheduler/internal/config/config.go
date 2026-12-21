// Package config loads and validates the scheduler's static configuration.
//
// Load accepts either the legacy single-backend JSON form (backend.url plus
// models[].backend_model) or the canonical form (backends[] plus
// models[].backends[]) and normalizes both into one runtime shape: static
// instances and per-model instance mappings. Mixing the two forms is an error.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"os"
	"regexp"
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

const (
	// DefaultMaxConcurrency is the per-instance execution capacity used when a
	// backend entry omits max_concurrency.
	DefaultMaxConcurrency = 1
	// DefaultQueueCapacity is the number of requests one public model may hold
	// waiting for capacity when the model omits queue_capacity.
	DefaultQueueCapacity = 16
	// DefaultQueueTimeout bounds how long one accepted request may wait for
	// capacity when the model omits queue_timeout.
	DefaultQueueTimeout = 15 * time.Second
	// DefaultShutdownTimeout bounds graceful process drain when the file omits
	// shutdown_timeout.
	DefaultShutdownTimeout = 15 * time.Second

	// ServerWriteTimeoutSlack is added to the longest configured queue wait
	// plus the execution timeout to form the HTTP server write deadline. It is
	// the one slack value shared by validation (overflow proof) and the runtime
	// server.
	ServerWriteTimeoutSlack = 15 * time.Second
)

const (
	// DefaultBackendInstanceID is the static instance identity that the legacy
	// backend.url form normalizes to.
	DefaultBackendInstanceID = "default"
	// DefaultHealthPath is the health endpoint used when a backend does not
	// configure health_path, in either the legacy or the canonical form.
	DefaultHealthPath = "/health"

	DefaultHealthCheckInterval = time.Second
	DefaultHealthCheckTimeout  = time.Second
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

// Instance is one static inference backend. URL is the chat-completions
// endpoint; HealthURL is the health endpoint on the same origin, derived from
// the configured health_path during Load. Neither value may carry userinfo, a
// query, or a fragment. MaxConcurrency is the number of executions the
// instance may run at once, shared by every model mapped to it.
type Instance struct {
	DiscoverLlama  bool
	ID             string
	URL            string
	HealthURL      string
	MaxConcurrency int
}

// Model maps a public cluster model ID to its backend instances. Backends is
// the configured selection order: the scheduler reserves the next healthy
// instance with free capacity in round-robin order starting from this list.
// QueueCapacity bounds how many requests may wait for capacity, and
// QueueTimeout bounds how long one request may wait.
type Model struct {
	ID            string
	Backends      []ModelBackend
	QueueCapacity int
	QueueTimeout  Duration
}

// ModelBackend maps one public model to the model name expected by one
// instance. BackendModel may be a local backend path and must never cross the
// scheduler boundary back to clients, logs, or monitor snapshots.
type ModelBackend struct {
	InstanceID   string
	BackendModel string
}

// MonitorConfig controls the single-instance browser monitor.
type MonitorConfig struct {
	HeartbeatExpiry  Duration `json:"heartbeat_expiry"`
	HeartbeatOffline Duration `json:"heartbeat_offline"`
	Devices          []Device `json:"devices,omitempty"`
	InstanceID       string   `json:"instance_id"`
	RefreshInterval  Duration `json:"refresh_interval"`
}

// DebugConfig permits an authenticated administrator to start a debug
// session. Capacity and Timeout bound held requests separately from model queues.
type DebugConfig struct {
	Enabled  bool     `json:"enabled"`
	Capacity int      `json:"capacity"`
	Timeout  Duration `json:"timeout"`
}

// Config is complete after Load returns; changes require a process restart.
// Instances and Models are the single normalized source of the instance/model
// mapping, whether the file used the legacy or the canonical form.
type Config struct {
	Debug               DebugConfig
	ManagedOnly         bool
	ListenAddress       string
	MaxRequestBodyBytes int64
	ExecutionTimeout    Duration
	HealthCheckInterval Duration
	HealthCheckTimeout  Duration
	ShutdownTimeout     Duration
	Monitor             MonitorConfig
	Instances           []Instance
	Models              []Model
}

// MaxQueueTimeout returns the longest configured per-model queue wait.
func (c Config) MaxQueueTimeout() time.Duration {
	longest := time.Duration(0)
	for _, model := range c.Models {
		if model.QueueTimeout.Duration > longest {
			longest = model.QueueTimeout.Duration
		}
	}
	return longest
}

// Include dynamically registered models, even alongside static mappings.
func (c Config) queueBudget() time.Duration {
	queue := c.MaxQueueTimeout()
	if !c.Debug.Enabled {
		return queue
	}
	return max(queue, DefaultQueueTimeout)
}

func (c Config) debugBudget() time.Duration {
	if c.Debug.Enabled {
		return c.Debug.Timeout.Duration
	}
	return 0
}

// ServerWriteTimeout returns the HTTP server write deadline: the longest
// allowed queue and optional debug waits, plus one execution timeout, plus the single slack
// value. Validation rejects configurations whose values would overflow this
// sum, so the addition here stays inside time.Duration.
func (c Config) ServerWriteTimeout() time.Duration {
	return c.queueBudget() + c.debugBudget() + c.ExecutionTimeout.Duration + ServerWriteTimeoutSlack
}

// Raw JSON shapes. backend/backends and backend_model/backends stay raw so
// normalization can reject explicitly mixed forms even when one side is null
// or empty: presence of the key, not its value, decides the form.
type fileConfig struct {
	Debug               DebugConfig     `json:"debug"`
	ManagedOnly         bool            `json:"managed_only"`
	ListenAddress       string          `json:"listen_address"`
	MaxRequestBodyBytes int64           `json:"max_request_body_bytes"`
	ExecutionTimeout    Duration        `json:"execution_timeout"`
	HealthCheckInterval Duration        `json:"health_check_interval"`
	HealthCheckTimeout  Duration        `json:"health_check_timeout"`
	ShutdownTimeout     Duration        `json:"shutdown_timeout"`
	Monitor             MonitorConfig   `json:"monitor"`
	Backend             json.RawMessage `json:"backend"`
	Backends            json.RawMessage `json:"backends"`
	Models              []fileModel     `json:"models"`
}

type fileModel struct {
	ID            string          `json:"id"`
	BackendModel  json.RawMessage `json:"backend_model"`
	Backends      json.RawMessage `json:"backends"`
	QueueCapacity json.RawMessage `json:"queue_capacity"`
	QueueTimeout  json.RawMessage `json:"queue_timeout"`
}

type fileBackend struct {
	URL            string          `json:"url"`
	HealthPath     json.RawMessage `json:"health_path"`
	MaxConcurrency json.RawMessage `json:"max_concurrency"`
}

type fileInstance struct {
	DiscoverLlama  bool            `json:"discover_llama"`
	ID             string          `json:"id"`
	URL            string          `json:"url"`
	HealthPath     json.RawMessage `json:"health_path"`
	MaxConcurrency json.RawMessage `json:"max_concurrency"`
}

type fileModelBackend struct {
	InstanceID   string `json:"instance_id"`
	BackendModel string `json:"backend_model"`
}

// Load reads one JSON object, rejects unknown fields, normalizes the legacy
// and canonical backend forms, and validates every value.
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

	raw := fileConfig{
		Debug:               DebugConfig{Capacity: 4, Timeout: Duration{30 * time.Second}},
		ListenAddress:       DefaultListenAddress,
		MaxRequestBodyBytes: DefaultMaxRequestBodyBytes,
		ExecutionTimeout:    Duration{Duration: DefaultExecutionTimeout},
		HealthCheckInterval: Duration{Duration: DefaultHealthCheckInterval},
		HealthCheckTimeout:  Duration{Duration: DefaultHealthCheckTimeout},
		ShutdownTimeout:     Duration{Duration: DefaultShutdownTimeout},
		Monitor: MonitorConfig{
			HeartbeatExpiry:  Duration{Duration: 35 * time.Second},
			HeartbeatOffline: Duration{Duration: 90 * time.Second},
			InstanceID:       DefaultMonitorInstanceID,
			RefreshInterval:  Duration{Duration: DefaultMonitorRefreshInterval},
		},
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("decode configuration: %w", err)
	}
	if err := requireEOF(decoder); err != nil {
		return Config{}, err
	}

	cfg, err := normalize(raw)
	if err != nil {
		return Config{}, fmt.Errorf("validate configuration: %w", err)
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

// decodeStrict decodes one raw JSON value with unknown-field rejection.
func decodeStrict(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

// normalize builds the single runtime instance/model mapping from whichever
// backend form the file used.
func normalize(raw fileConfig) (Config, error) {
	cfg := Config{
		Debug:               raw.Debug,
		ListenAddress:       raw.ListenAddress,
		MaxRequestBodyBytes: raw.MaxRequestBodyBytes,
		ExecutionTimeout:    raw.ExecutionTimeout,
		HealthCheckInterval: raw.HealthCheckInterval,
		HealthCheckTimeout:  raw.HealthCheckTimeout,
		ShutdownTimeout:     raw.ShutdownTimeout,
		Monitor:             raw.Monitor,
	}

	legacy := raw.Backend != nil
	canonical := raw.Backends != nil
	if raw.ManagedOnly && !legacy && !canonical && len(raw.Models) == 0 {
		cfg.ManagedOnly = true
		return cfg, nil
	}
	switch {
	case legacy && canonical:
		return Config{}, errors.New("backend and backends must not be combined; use exactly one form")
	case !legacy && !canonical:
		return Config{}, errors.New("one of backend or backends is required")
	}
	if legacy && len(raw.Models) == 0 {
		return Config{}, errors.New("models must contain at least one model")
	}

	if legacy {
		var backend fileBackend
		if err := decodeStrict(raw.Backend, &backend); err != nil {
			return Config{}, fmt.Errorf("decode backend: %w", err)
		}
		instances, err := normalizeInstances([]fileInstance{{ID: DefaultBackendInstanceID, URL: backend.URL, HealthPath: backend.HealthPath, MaxConcurrency: backend.MaxConcurrency}})
		if err != nil {
			return Config{}, err
		}
		cfg.Instances = instances
		for _, model := range raw.Models {
			if model.Backends != nil {
				return Config{}, fmt.Errorf("model %q must not use backends together with the legacy backend form", model.ID)
			}
			var backendModel string
			if model.BackendModel != nil {
				if err := decodeStrict(model.BackendModel, &backendModel); err != nil {
					return Config{}, fmt.Errorf("decode backend_model for model %q: %w", model.ID, err)
				}
			}
			queue, err := normalizeModelQueue(model)
			if err != nil {
				return Config{}, err
			}
			cfg.Models = append(cfg.Models, Model{
				ID:            model.ID,
				Backends:      []ModelBackend{{InstanceID: DefaultBackendInstanceID, BackendModel: backendModel}},
				QueueCapacity: queue.capacity,
				QueueTimeout:  queue.timeout,
			})
		}
		return cfg, nil
	}

	var fileInstances []fileInstance
	if err := decodeStrict(raw.Backends, &fileInstances); err != nil {
		return Config{}, fmt.Errorf("decode backends: %w", err)
	}
	if len(fileInstances) == 0 {
		return Config{}, errors.New("backends must contain at least one instance")
	}
	instances, err := normalizeInstances(fileInstances)
	if err != nil {
		return Config{}, err
	}
	cfg.Instances = instances
	for _, i := range instances {
		if i.DiscoverLlama {
			cfg.Models = append(cfg.Models, Model{ID: i.ID, QueueCapacity: DefaultQueueCapacity, QueueTimeout: Duration{DefaultQueueTimeout}, Backends: []ModelBackend{{InstanceID: i.ID}}})
		}
	}
	for _, model := range raw.Models {
		if model.BackendModel != nil {
			return Config{}, fmt.Errorf("model %q must not use backend_model together with the canonical backends form", model.ID)
		}
		if model.Backends == nil {
			return Config{}, fmt.Errorf("model %q must map to at least one backend instance", model.ID)
		}
		var mappings []fileModelBackend
		if err := decodeStrict(model.Backends, &mappings); err != nil {
			return Config{}, fmt.Errorf("decode backends for model %q: %w", model.ID, err)
		}
		normalized := Model{ID: model.ID}
		for _, mapping := range mappings {
			normalized.Backends = append(normalized.Backends, ModelBackend{
				InstanceID:   mapping.InstanceID,
				BackendModel: mapping.BackendModel,
			})
		}
		queue, err := normalizeModelQueue(model)
		if err != nil {
			return Config{}, err
		}
		normalized.QueueCapacity = queue.capacity
		normalized.QueueTimeout = queue.timeout
		cfg.Models = append(cfg.Models, normalized)
	}
	return cfg, nil
}

// modelQueue holds the resolved per-model waiting limits.
type modelQueue struct {
	capacity int
	timeout  Duration
}

// normalizeModelQueue resolves the optional per-model queue settings, keeping
// the documented defaults for absent keys.
func normalizeModelQueue(model fileModel) (modelQueue, error) {
	queue := modelQueue{capacity: DefaultQueueCapacity, timeout: Duration{Duration: DefaultQueueTimeout}}
	capacity, err := decodeOptionalInt(model.QueueCapacity)
	if err != nil {
		return modelQueue{}, fmt.Errorf("model %q queue_capacity %w", model.ID, err)
	}
	if capacity != nil {
		queue.capacity = *capacity
	}
	timeout, err := decodeOptionalDuration(model.QueueTimeout)
	if err != nil {
		return modelQueue{}, fmt.Errorf("model %q queue_timeout %w", model.ID, err)
	}
	if timeout != nil {
		queue.timeout = *timeout
	}
	return queue, nil
}

// decodeOptionalInt decodes an optional integer field. An absent key selects
// the caller's default; an explicit null is rejected rather than silently
// defaulted, matching every other optional field.
func decodeOptionalInt(raw json.RawMessage) (*int, error) {
	if raw == nil {
		return nil, nil
	}
	var value *int
	if err := decodeStrict(raw, &value); err != nil {
		return nil, errors.New("must be an integer")
	}
	if value == nil {
		return nil, errors.New("must be an integer, not null")
	}
	return value, nil
}

// decodeOptionalDuration decodes an optional duration string with the same
// absent-versus-null rule as decodeOptionalInt.
func decodeOptionalDuration(raw json.RawMessage) (*Duration, error) {
	if raw == nil {
		return nil, nil
	}
	var value *Duration
	if err := decodeStrict(raw, &value); err != nil {
		return nil, errors.New("must be a valid Go duration string")
	}
	if value == nil {
		return nil, errors.New("must be a duration string, not null")
	}
	return value, nil
}

// normalizeInstances validates the file backend entries and builds the
// runtime instances in one pass, deriving each same-origin health URL at
// construction so the runtime never reconstructs endpoints. One ID is one
// already-running execution endpoint: an exact duplicate chat URL is
// rejected so a copied endpoint cannot silently obtain a second independent
// capacity allocation. The comparison is the exact configured string only;
// alternate spellings of the same address are not canonicalized.
func normalizeInstances(fileInstances []fileInstance) ([]Instance, error) {
	instances := make([]Instance, 0, len(fileInstances))
	seen := make(map[string]struct{}, len(fileInstances))
	seenURLs := make(map[string]struct{}, len(fileInstances))
	for _, entry := range fileInstances {
		if !validInstanceID(entry.ID) {
			return nil, errors.New("backend instance id must use only ASCII letters, digits, dots, underscores, and hyphens, with at least one letter or digit")
		}
		if _, exists := seen[entry.ID]; exists {
			return nil, fmt.Errorf("duplicate backend instance id %q", entry.ID)
		}
		seen[entry.ID] = struct{}{}
		if err := validateBackendURL(fmt.Sprintf("backend instance %q url", entry.ID), entry.URL); err != nil {
			return nil, err
		}
		if _, exists := seenURLs[entry.URL]; exists {
			return nil, errors.New("backend chat URLs must be unique; map the models to one instance instead of copying an endpoint")
		}
		seenURLs[entry.URL] = struct{}{}
		healthPath, err := decodeHealthPath(entry.HealthPath)
		if err != nil {
			return nil, fmt.Errorf("backend instance %q: %w", entry.ID, err)
		}
		healthURL, err := resolveHealthURL(entry.URL, healthPath)
		if err != nil {
			return nil, fmt.Errorf("backend instance %q: %w", entry.ID, err)
		}
		maxConcurrency := DefaultMaxConcurrency
		configured, err := decodeOptionalInt(entry.MaxConcurrency)
		if err != nil {
			return nil, fmt.Errorf("backend instance %q max_concurrency %w", entry.ID, err)
		}
		if configured != nil {
			if *configured < 1 {
				return nil, fmt.Errorf("backend instance %q max_concurrency must be a positive integer", entry.ID)
			}
			maxConcurrency = *configured
		}
		instances = append(instances, Instance{DiscoverLlama: entry.DiscoverLlama, ID: entry.ID, URL: entry.URL, HealthURL: healthURL, MaxConcurrency: maxConcurrency})
	}
	return instances, nil
}

// validInstanceID reports whether id is a public safe label. Instance IDs
// appear in monitor status and request logs, so they must be plain ASCII
// labels that can never spell an endpoint, a path, or a control sequence.
func validInstanceID(id string) bool {
	return backendInstanceIDPattern.MatchString(id) && backendInstanceIDAlnumPattern.MatchString(id)
}

var (
	backendInstanceIDPattern      = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	backendInstanceIDAlnumPattern = regexp.MustCompile(`[A-Za-z0-9]`)
)

// decodeHealthPath resolves the optional health_path of one backend entry.
// An absent key selects DefaultHealthPath; an explicit null is rejected
// rather than silently defaulted, matching every other optional field.
func decodeHealthPath(raw json.RawMessage) (string, error) {
	if raw == nil {
		return DefaultHealthPath, nil
	}
	var configured *string
	if err := decodeStrict(raw, &configured); err != nil {
		return "", errors.New("health_path must be a string")
	}
	if configured == nil {
		return "", errors.New("health_path must be a string, not null")
	}
	return *configured, nil
}

func (c Config) validate() error {
	if err := validateListenAddress(c.ListenAddress); err != nil {
		return err
	}
	if c.MaxRequestBodyBytes <= 0 || c.MaxRequestBodyBytes > MaxRequestBodyBytes {
		return fmt.Errorf("max_request_body_bytes must be between 1 and %d", MaxRequestBodyBytes)
	}
	if err := validateConfiguredDuration("execution_timeout", c.ExecutionTimeout.Duration); err != nil {
		return err
	}
	if err := validateConfiguredDuration("health_check_interval", c.HealthCheckInterval.Duration); err != nil {
		return err
	}
	if err := validateConfiguredDuration("health_check_timeout", c.HealthCheckTimeout.Duration); err != nil {
		return err
	}
	if err := validateConfiguredDuration("shutdown_timeout", c.ShutdownTimeout.Duration); err != nil {
		return err
	}
	if c.Monitor.InstanceID == "" || strings.TrimSpace(c.Monitor.InstanceID) != c.Monitor.InstanceID {
		return errors.New("monitor.instance_id must be non-empty and have no surrounding whitespace")
	}
	if err := validateConfiguredDuration("monitor.refresh_interval", c.Monitor.RefreshInterval.Duration); err != nil {
		return err
	}
	if c.Monitor.HeartbeatExpiry.Duration < time.Second || c.Monitor.HeartbeatOffline.Duration <= c.Monitor.HeartbeatExpiry.Duration {
		return errors.New("monitor.heartbeat_expiry must be at least 1s and less than monitor.heartbeat_offline")
	}
	// The server write deadline covers the queue and debug waits, one execution
	// timeout plus slack; compare through subtraction so the check itself
	// cannot overflow time.Duration.
	if c.Debug.Enabled && (c.Debug.Capacity < 1 || c.Debug.Capacity > 64 || c.Debug.Timeout.Duration < time.Millisecond || c.Debug.Timeout.Duration > 5*time.Minute) {
		return errors.New("debug requires capacity 1..64 and timeout 1ms..5m")
	}
	if c.queueBudget() > time.Duration(math.MaxInt64)-c.ExecutionTimeout.Duration-ServerWriteTimeoutSlack-c.debugBudget() {
		return errors.New("queue_timeout and execution_timeout together exceed the supported maximum duration")
	}
	if err := c.validateDevices(); err != nil {
		return err
	}
	if c.ManagedOnly {
		return nil
	}
	return c.validateModels()
}

// validateConfiguredDuration enforces the positive-only duration rule.
// Derived-deadline overflow is checked once, against the real queue plus
// execution plus slack sum, instead of through an arbitrary per-value cap.
func validateConfiguredDuration(name string, value time.Duration) error {
	if value <= 0 {
		return fmt.Errorf("%s must be a positive duration", name)
	}
	return nil
}

func (c Config) validateModels() error {
	if len(c.Models) == 0 {
		return errors.New("models must contain at least one model")
	}
	instances := make(map[string]bool, len(c.Instances))
	for _, instance := range c.Instances {
		instances[instance.ID] = instance.DiscoverLlama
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
		if len(model.Backends) == 0 {
			return fmt.Errorf("model %q must map to at least one backend instance", model.ID)
		}
		if model.QueueCapacity < 1 {
			return fmt.Errorf("queue_capacity for model %q must be a positive integer", model.ID)
		}
		if err := validateConfiguredDuration(fmt.Sprintf("queue_timeout for model %q", model.ID), model.QueueTimeout.Duration); err != nil {
			return err
		}
		mapped := make(map[string]struct{}, len(model.Backends))
		for _, mapping := range model.Backends {
			if _, exists := instances[mapping.InstanceID]; !exists {
				// The reference is arbitrary user input, not a configured safe
				// label, so the error must not present it as an instance ID.
				return fmt.Errorf("model %q references an unknown backend instance", model.ID)
			}
			if _, exists := mapped[mapping.InstanceID]; exists {
				return fmt.Errorf("model %q maps backend instance %q more than once", model.ID, mapping.InstanceID)
			}
			mapped[mapping.InstanceID] = struct{}{}
			if instances[mapping.InstanceID] {
				if model.ID != mapping.InstanceID || mapping.BackendModel != "" {
					return errors.New("automatic instance cannot have manual mappings")
				}
				continue
			}
			if strings.TrimSpace(mapping.BackendModel) == "" {
				return fmt.Errorf("backend_model for model %q must be non-empty", model.ID)
			}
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

func validateBackendURL(name, value string) error {
	// Reject raw query/fragment markers even when empty: an endpoint is an
	// origin plus path, and "?"/"#" always start a query or fragment.
	if strings.ContainsAny(value, "?#") {
		return fmt.Errorf("%s must not contain a query or fragment", name)
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Opaque != "" || parsed.Hostname() == "" {
		return fmt.Errorf("%s must be a valid absolute HTTP(S) URL", name)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%s scheme must be http or https", name)
	}
	// An omitted port uses the scheme default.
	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return fmt.Errorf("%s port must be between 1 and 65535", name)
		}
	}
	if parsed.User != nil {
		return fmt.Errorf("%s must not contain user information", name)
	}
	return nil
}

// resolveHealthURL joins a validated root-relative health path with the
// instance origin. The path is parsed as a URI path so percent-encoded
// segments keep their RawPath and reach the wire exactly once. Building the
// URL from the validated scheme and host makes the same-origin rule
// structural: the path can never introduce another origin, a query, or a
// fragment. Error messages stay static so rejected values are never echoed.
func resolveHealthURL(rawURL, healthPath string) (string, error) {
	if !strings.HasPrefix(healthPath, "/") || strings.HasPrefix(healthPath, "//") {
		return "", errors.New("health_path must be a root-relative path with a single leading /")
	}
	// Reject raw query/fragment markers even when empty, and backslashes in
	// raw form: neither can appear in a safe root-relative path.
	if strings.ContainsAny(healthPath, "?#") {
		return "", errors.New("health_path must not contain a query or fragment")
	}
	if strings.Contains(healthPath, `\`) {
		return "", errors.New("health_path must not contain a backslash")
	}
	parsed, err := url.Parse(healthPath)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" {
		return "", errors.New("health_path must be a valid root-relative URI path")
	}
	if strings.Contains(parsed.Path, `\`) {
		return "", errors.New("health_path must not contain a backslash")
	}
	base, err := url.Parse(rawURL)
	if err != nil {
		return "", errors.New("url must be a valid absolute HTTP(S) URL")
	}
	return (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: parsed.Path, RawPath: parsed.RawPath}).String(), nil
}
