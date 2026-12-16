// Package transport exposes the supported OpenAI-compatible inference endpoint
// and the embedded Vue monitor HTTP endpoints.
package transport

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

type handler struct {
	state    *scheduler.DispatchState
	executor *runtime.Executor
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
func NewHandler(cfg config.Config, state *scheduler.DispatchState, executor *runtime.Executor, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &handler{
		state:    state,
		executor: executor,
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
	var completion runtime.ChatCompletion
	var failed *runtime.Failure
	var rejected *scheduler.Rejection
	queueWait, rejected = h.state.Dispatch(r.Context(), requestID, model, func(instance config.Instance, backendModel string) (bool, string) {
		backendInstance = instance.ID
		dispatched = true
		executionStarted := time.Now()
		var demote bool
		completion, failed, demote = h.executor.Execute(r.Context(), requestID, model, instance, request.forBackend(backendModel))
		execution = time.Since(executionStarted)
		if failed != nil {
			return demote, failed.Kind
		}
		return demote, "completed"
	})
	if rejected != nil {
		status := http.StatusServiceUnavailable
		switch rejected.Kind {
		case "model_not_found":
			status = http.StatusNotFound
		case "queue_full":
			status = http.StatusTooManyRequests
		case "backend_unavailable":
			status = http.StatusBadGateway
		}
		writeError(writer, status, rejected.Kind, rejected.Message)
		return
	}
	if failed != nil {
		writeError(writer, failed.Status, failed.Kind, failed.Message)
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
