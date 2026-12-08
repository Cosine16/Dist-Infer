// Package scheduler exposes the supported OpenAI-compatible inference endpoint
// and the embedded single-instance monitor HTTP endpoints.
package scheduler

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

type handler struct {
	models    modelResolver
	instances map[string]config.Instance
	health    *HealthChecker
	executor  *inferenceExecutor
	monitor   monitorHandler
	maxBody   int64
	logger    *slog.Logger
	nextID    atomic.Uint64
}

// NewHandler builds a handler over the validated static instances. Configuration
// is expected to have passed config.Load validation, and health must come from
// NewHealthChecker with the same configuration; probing starts only when the
// caller runs the checker, never as a side effect of this constructor.
func NewHandler(cfg config.Config, health *HealthChecker, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	instances := make(map[string]config.Instance, len(cfg.Instances))
	for _, instance := range cfg.Instances {
		instances[instance.ID] = instance
	}
	return &handler{
		models:    newModelResolver(cfg.Models),
		instances: instances,
		health:    health,
		executor:  newInferenceExecutor(cfg.ExecutionTimeout.Duration, health),
		monitor:   newMonitorHandler(cfg, health),
		maxBody:   cfg.MaxRequestBodyBytes,
		logger:    logger,
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	// Request IDs are process-local and restart with the scheduler; they are not
	// persistent cluster-wide job identifiers.
	requestID := fmt.Sprintf("req-%016x", h.nextID.Add(1))
	writer := &statusWriter{ResponseWriter: w}
	writer.Header().Set("X-Request-ID", requestID)

	model := ""
	backendInstance := ""
	// dispatched records entry into one backend execution attempt. It does not
	// prove that the backend received, completed, or successfully applied it.
	dispatched := false
	var execution time.Duration
	defer func() {
		attributes := []any{
			"request_id", requestID,
			"model", model,
			"dispatched", dispatched,
			"status", writer.statusCode(),
			"duration_ms", time.Since(started).Milliseconds(),
		}
		if dispatched {
			attributes = append(attributes,
				"backend_instance", backendInstance,
				"execution_ms", execution.Milliseconds(),
			)
		}
		h.logger.Info("request completed", attributes...)
	}()

	if r.URL.Path == "/api/v1/monitor/status" {
		h.monitor.serveStatus(writer, r)
		return
	}
	if r.URL.Path == "/" {
		h.monitor.servePage(writer, r)
		return
	}
	if r.URL.Path == "/monitor.mjs" {
		h.monitor.serveScript(writer, r)
		return
	}

	if r.URL.Path != "/v1/chat/completions" {
		writeError(writer, http.StatusNotFound, "not_found", "endpoint not found")
		return
	}
	if r.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		writeError(writer, http.StatusMethodNotAllowed, "invalid_request_error", "method must be POST")
		return
	}
	if r.URL.RawQuery != "" {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "query parameters are not supported")
		return
	}

	body := http.MaxBytesReader(writer, r.Body, h.maxBody)
	request, err := decodeChatRequest(body)
	if err != nil {
		message := "invalid request"
		var public *requestError
		if errors.As(err, &public) {
			message = public.message
		}
		writeError(writer, http.StatusBadRequest, "invalid_request_error", message)
		return
	}
	model = request.Model
	mappings, exists := h.models.resolve(model)
	if !exists {
		writeError(writer, http.StatusNotFound, "model_not_found", "cluster model is not configured")
		return
	}

	instance, backendModel, available := h.selectBackend(mappings)
	if !available {
		writeError(writer, http.StatusServiceUnavailable, "backend_unavailable", "no healthy inference backend is available for the cluster model")
		return
	}
	backendInstance = instance.ID
	dispatched = true
	executionStarted := time.Now()
	completion, failed := h.executor.execute(r.Context(), requestID, model, instance, request.forBackend(backendModel))
	execution = time.Since(executionStarted)
	if failed != nil {
		writeError(writer, failed.status, failed.kind, failed.message)
		return
	}
	writeJSON(writer, http.StatusOK, completion)
}

// selectBackend picks the first configured mapping whose instance is currently
// healthy. Selection order is the model's configured backends order.
func (h *handler) selectBackend(mappings []config.ModelBackend) (config.Instance, string, bool) {
	for _, mapping := range mappings {
		if h.health.available(mapping.InstanceID) {
			return h.instances[mapping.InstanceID], mapping.BackendModel, true
		}
	}
	return config.Instance{}, "", false
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}
