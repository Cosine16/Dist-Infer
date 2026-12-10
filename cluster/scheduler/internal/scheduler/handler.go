// Package scheduler exposes the supported OpenAI-compatible inference endpoint
// and the embedded Vue monitor HTTP endpoints.
package scheduler

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

type handler struct {
	models   modelResolver
	state    *DispatchState
	executor *inferenceExecutor
	monitor  monitorHandler
	maxBody  int64
	logger   *slog.Logger
	nextID   atomic.Uint64
}

// NewHandler builds a handler over the validated static configuration and the
// dispatch state that owns instance health, capacity, and queues. Configuration
// is expected to have passed config.Load validation, and state must come from
// NewDispatchState with the same configuration and health checker; probing
// starts only when the caller runs the checker, never as a side effect of this
// constructor. Every request answers to its own incoming request context; the
// process binds the application context through http.Server.BaseContext, so no
// per-request bookkeeping is needed here.
func NewHandler(cfg config.Config, state *DispatchState, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &handler{
		models:   newModelResolver(cfg.Models),
		state:    state,
		executor: newInferenceExecutor(cfg.ExecutionTimeout.Duration),
		monitor:  newMonitorHandler(cfg, state),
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
	backendInstance := ""
	// dispatched records entry into one backend execution attempt. It does not
	// prove that the backend received, completed, or successfully applied it.
	dispatched := false
	var queueWait, execution time.Duration
	defer func() {
		attributes := []any{
			"request_id", requestID,
			"model", model,
			"dispatched", dispatched,
			"status", writer.statusCode(),
			"queue_ms", queueWait.Milliseconds(),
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
	if strings.HasPrefix(r.URL.Path, "/assets/") {
		h.monitor.serveAsset(writer, r)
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
	_, exists := h.models.resolve(model)
	if !exists {
		writeError(writer, http.StatusNotFound, "model_not_found", "cluster model is not configured")
		return
	}

	reserved, waited, denied := h.state.acquire(r.Context(), model)
	queueWait = waited
	if denied != nil {
		writeError(writer, denied.status, denied.kind, denied.message)
		return
	}
	// The reservation is released after the cancellation check and after
	// execution — never after the client response write: a slow or blocked
	// client must not hold an execution slot the backend already finished
	// with. Release and demotion are atomic under the dispatch lock.
	if r.Context().Err() != nil {
		// The caller canceled after assignment but before execution: release
		// the slot without marking dispatch and without making a backend POST.
		h.state.release(reserved, false)
		writeError(writer, http.StatusBadGateway, "backend_unavailable", "the request was canceled while waiting for inference capacity")
		return
	}
	backendInstance = reserved.instance.id
	dispatched = true

	executionStarted := time.Now()
	// The backend call answers to the request context: client cancellation and
	// the process-level BaseContext cancellation (hard shutdown) both propagate.
	completion, failed, executorDemote := h.executor.execute(r.Context(), requestID, model, config.Instance{
		ID:  reserved.instance.id,
		URL: reserved.instance.url,
	}, request.forBackend(reserved.backend))
	execution = time.Since(executionStarted)
	h.state.release(reserved, executorDemote)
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
