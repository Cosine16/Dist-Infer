package transport

import (
	"errors"
	"net/http"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/inference"
)

func (h *handler) serveChat(writer http.ResponseWriter, r *http.Request, requestID string, attempt *inference.Attempt) {
	reject := func(status int, message string) {
		outcome := "validation_rejected"
		if r.Context().Err() != nil {
			outcome = "canceled"
		}
		h.chat.State.FinishTrace(requestID, outcome)
		writeError(writer, status, "invalid_request_error", message)
	}
	if r.Method != http.MethodPost {
		writer.Header().Set("Allow", http.MethodPost)
		reject(http.StatusMethodNotAllowed, "method must be POST")
		return
	}
	if r.URL.RawQuery != "" {
		reject(http.StatusBadRequest, "query parameters are not supported")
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
		reject(http.StatusBadRequest, message)
		return
	}
	service := h.chat
	if targets := r.Header.Values("X-Backend-Instance"); len(targets) > 0 {
		if len(targets) != 1 || targets[0] == "" {
			reject(http.StatusBadRequest, "expected one instance")
			return
		}
		service.Target = targets[0]
	}
	result := service.Chat(r.Context(), requestID, request.toChatRequest())
	*attempt = result.Attempt
	outcome := "validation_rejected"
	switch {
	case result.Rejected != nil:
		if result.Rejected.Kind == "backend_unavailable" {
			outcome = "canceled"
		} else if result.Rejected.Kind == "model_not_found" {
			attempt.Model = ""
		} else {
			outcome = result.Rejected.Kind
		}
	case result.Failed != nil && r.Context().Err() != nil:
		outcome = "canceled"
	case result.Failed != nil:
		outcome = result.Failed.Kind
	default:
		outcome = "completed"
	}
	h.chat.State.FinishTrace(requestID, outcome)
	writeChatResult(writer, result)
}
