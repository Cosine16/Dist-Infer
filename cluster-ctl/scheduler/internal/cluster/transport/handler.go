// Package transport exposes the supported OpenAI-compatible inference endpoint
// and the embedded Vue monitor HTTP endpoints.
package transport

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/inference"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

type handler struct {
	debugToken string
	chat       inference.Service
	monitor    monitorHandler
	maxBody    int64
	logger     *slog.Logger
	nextID     atomic.Uint64
}

// NewHandler builds a handler over the validated static configuration and the
// dispatch state that owns instance health, capacity, and queues. Configuration
// is expected to have passed config.Load validation, and state must come from
// NewDispatchState with the same configuration as the registry; probing
// starts only when the caller runs the registry, never as a side effect of this
// constructor. Every request answers to its own incoming request context; the
// process binds the application context through http.Server.BaseContext.
// Use one handler per state so request IDs stay unique within its session.
func NewHandler(cfg config.Config, state *scheduler.DispatchState, registry *discovery.Registry, executor inference.Backend, logger *slog.Logger) *handler {
	if logger == nil {
		logger = slog.Default()
	}
	var token string
	if cfg.Debug.Enabled {
		admin := os.Getenv("CLUSTER_ADMIN_TOKEN")
		if len(admin) >= 24 && admin != os.Getenv("CLUSTER_JOIN_TOKEN") {
			token = admin
		}
	}
	return &handler{
		debugToken: token,
		chat:       inference.Service{State: state, Backend: executor},
		monitor:    newMonitorHandler(cfg, state, registry),
		maxBody:    cfg.MaxRequestBodyBytes,
		logger:     logger,
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	// Request IDs are process-local and restart with the scheduler; they are not
	// persistent cluster-wide job identifiers.
	requestID := fmt.Sprintf("req-%016x", h.nextID.Add(1))
	writer := &statusWriter{ResponseWriter: w}
	writer.Header().Set("X-Request-ID", requestID)
	writer.Header().Set("X-Monitor-Session", h.monitor.session)

	var attempt inference.Attempt
	var traceID, outcome string
	queueMeasured := false
	defer func() {
		attributes := []any{
			"request_id", requestID,
			"session", h.monitor.session,
			"model", attempt.Model,
			"dispatched", attempt.Dispatched,
			"status", writer.statusCode(),
			"debug_ms", attempt.DebugWait.Milliseconds(),
			"queue_ms", attempt.QueueWait.Milliseconds(),
			"duration_ms", time.Since(started).Milliseconds(),
		}
		if traceID != "" {
			attributes = append(attributes, "trace_id", traceID, "outcome", outcome)
			if queueMeasured {
				attributes = append(attributes, "queue_us", attempt.QueueWait.Microseconds())
			}
		}
		if attempt.Dispatched {
			attributes = append(attributes,
				"backend_instance", attempt.Instance,
				"execution_ms", attempt.Execution.Milliseconds(),
				"execution_us", attempt.Execution.Microseconds(),
			)
		}
		h.logger.Info("request completed", attributes...)
	}()

	if r.URL.Path == "/api/v1/debug" && h.debugToken != "" {
		h.serveDebug(writer, r, requestID)
		return
	}
	if r.URL.Path == requestsPath || strings.HasPrefix(r.URL.Path, requestsPath+"/") {
		h.monitor.serveRequests(writer, r)
		return
	}
	if r.URL.Path == "/api/v1/monitor/status" {
		h.monitor.serveStatus(writer, r)
		return
	}
	if r.URL.Path == "/" {
		h.monitor.servePage(writer, r)
		return
	}
	if r.URL.Path == "/docs" {
		http.Redirect(writer, r, "/docs/", http.StatusPermanentRedirect)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/docs/") {
		if !allowMonitorRead(writer, r) {
			return
		}
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Cache-Control", "no-cache")
		monitorDocs.ServeHTTP(writer, r)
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
	// The random monitor session keeps trace IDs distinct when another handler
	// or a restarted scheduler reuses the process-local request ID.
	traceID = h.monitor.session + "-" + requestID
	writer.Header().Set("X-Trace-ID", traceID)
	h.chat.State.BeginTrace(requestID, traceID, started)
	outcome, queueMeasured = h.serveChat(writer, r, requestID, &attempt)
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
