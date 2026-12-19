package transport

import (
	"errors"
	"net/http"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/inference"
)

func (h *handler) serveChat(writer http.ResponseWriter, r *http.Request, requestID string, attempt *inference.Attempt) {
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
	service := h.chat
	if targets := r.Header.Values("X-Backend-Instance"); len(targets) > 0 {
		if len(targets) != 1 || targets[0] == "" {
			writeError(writer, 400, "invalid_request_error", "expected one instance")
			return
		}
		service.Target = targets[0]
	}
	result := service.Chat(r.Context(), requestID, request.toChatRequest())
	*attempt = result.Attempt
	writeChatResult(writer, result)
}
