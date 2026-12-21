package transport

import (
	"errors"
	"net/http"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/inference"
)

func (h *handler) serveChat(writer http.ResponseWriter, r *http.Request, requestID string, attempt *inference.Attempt) (string, bool) {
	reject := func(status int, message string) (string, bool) {
		outcome := "validation_rejected"
		if r.Context().Err() != nil {
			outcome = "canceled"
		}
		h.chat.State.FinishTrace(requestID, outcome)
		writeError(writer, status, "invalid_request_error", message)
		return outcome, false
	}
	if r.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		return reject(http.StatusMethodNotAllowed, "method must be POST")
	}
	if r.URL.RawQuery != "" {
		return reject(http.StatusBadRequest, "query parameters are not supported")
	}

	body := http.MaxBytesReader(writer, r.Body, h.maxBody)
	request, err := decodeChatRequest(body)
	if err != nil {
		message := "invalid request"
		var public *requestError
		if errors.As(err, &public) {
			message = public.message
		}
		return reject(http.StatusBadRequest, message)
	}
	service := h.chat
	if targets := r.Header.Values("X-Backend-Instance"); len(targets) > 0 {
		if len(targets) != 1 || targets[0] == "" {
			return reject(http.StatusBadRequest, "expected one instance")
		}
		service.Target = targets[0]
	}
	result := service.Chat(r.Context(), requestID, request.toChatRequest())
	*attempt = result.Attempt
	outcome := "completed"
	switch {
	case result.Rejected != nil:
		outcome = result.Rejected.Outcome()
		if outcome == "validation_rejected" {
			attempt.Model = ""
		}
	case result.Failed != nil:
		outcome = result.Failed.Outcome()
	}
	attempt.DebugWait = h.chat.State.FinishTrace(requestID, outcome)
	writeChatResult(writer, result)
	return outcome, true
}
