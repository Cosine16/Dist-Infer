package transport

import (
	"encoding/json"
	"net/http"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/inference"
)

type errorResponse struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, kind, message string) {
	writeJSON(w, status, errorResponse{Error: apiError{Message: message, Type: kind}})
}

func writeChatResult(writer http.ResponseWriter, result inference.Result) {
	if rejected := result.Rejected; rejected != nil {
		status := http.StatusServiceUnavailable
		switch rejected.Kind {
		case "model_not_found":
			status = http.StatusNotFound
		case "debug_timeout":
			status = http.StatusGatewayTimeout
		case "debug_canceled":
			status = http.StatusConflict
		case "queue_full", "debug_queue_full":
			status = http.StatusTooManyRequests
		case "backend_unavailable":
			status = http.StatusBadGateway
		}
		writeError(writer, status, rejected.Kind, rejected.Message)
		return
	}
	if failed := result.Failed; failed != nil {
		writeError(writer, failed.Status, failed.Kind, failed.Message)
		return
	}
	writeJSON(writer, http.StatusOK, result.Completion)
}
