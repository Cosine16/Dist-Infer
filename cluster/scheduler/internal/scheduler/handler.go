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
	models   modelResolver
	executor *inferenceExecutor
	monitor  monitorHandler
	maxBody  int64
	logger   *slog.Logger
	nextID   atomic.Uint64
}

// NewHandler builds a handler for exactly one static backend. Configuration is
// expected to have passed config.Load validation.
func NewHandler(cfg config.Config, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	models := newModelResolver(cfg.Models)
	executor := newInferenceExecutor(cfg.Backend.URL, cfg.ExecutionTimeout.Duration)
	return &handler{
		models:   models,
		executor: executor,
		monitor:  newMonitorHandler(cfg),
		maxBody:  cfg.MaxRequestBodyBytes,
		logger:   logger,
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
				"backend_instance", "default",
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
	backendModel, exists := h.models.resolve(model)
	if !exists {
		writeError(writer, http.StatusNotFound, "model_not_found", "cluster model is not configured")
		return
	}

	dispatched = true
	executionStarted := time.Now()
	completion, failed := h.executor.execute(r.Context(), requestID, model, request.forBackend(backendModel))
	execution = time.Since(executionStarted)
	if failed != nil {
		writeError(writer, failed.status, failed.kind, failed.message)
		return
	}
	writeJSON(writer, http.StatusOK, completion)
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
