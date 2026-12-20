package transport

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
)

var requestPattern = regexp.MustCompile("^req-[0-9a-f]{16}$")

func (h *handler) serveDebug(w http.ResponseWriter, r *http.Request, requestID string) {
	w.Header().Set("Cache-Control", "no-store")
	actor, action, target, result := "anonymous", "access", "", "denied"
	defer func() {
		h.logger.Info("debug operation", "actor", actor, "action", action, "request_id", requestID, "target_id", target, "result", result, "session", h.monitor.session)
	}()
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if r.TLS == nil && !net.ParseIP(host).IsLoopback() {
		writeError(w, 403, "secure_transport_required", "use TLS or loopback")
		return
	}
	if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.debugToken)) != 1 {
		writeError(w, 401, "unauthorized", "administrator required")
		return
	}
	actor = "admin"
	result = "invalid_command"
	if r.URL.RawQuery != "" {
		writeError(w, 400, result, "no query parameters")
		return
	}
	var cmd *scheduler.DebugCommand
	switch r.Method {
	case "GET":
		action = "inspect"
	case "POST":
		var body struct {
			Session string `json:"session"`
			scheduler.DebugCommand
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || !validDebugCommand(body.DebugCommand) {
			writeError(w, 400, result, "invalid debug command")
			return
		}
		cmd = &body.DebugCommand
		action, target = cmd.Action, cmd.ID
		if body.Session != h.monitor.session {
			result = "stale_session"
			writeError(w, 409, result, "scheduler session changed")
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		writeError(w, 405, result, "use GET or POST")
		return
	}
	view, reason := h.chat.State.Debug(cmd)
	if reason != "" {
		result = reason
		writeError(w, 409, reason, "refresh debug state")
		return
	}
	result = "ok"
	writeJSON(w, 200, struct {
		Session string `json:"session"`
		scheduler.DebugView
	}{h.monitor.session, view})
}

// Never log user-provided action names, arbitrary IDs or request bodies.
func validDebugCommand(c scheduler.DebugCommand) bool {
	switch c.Action {
	case "enable", "disable", "disarm":
		return c.Model == "" && c.ID == ""
	case "arm":
		return c.Model != "" && c.ID == ""
	case "release", "cancel":
		return c.Model == "" && requestPattern.MatchString(c.ID)
	}
	return false
}
