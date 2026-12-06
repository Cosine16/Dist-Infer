package scheduler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

type chatCompletion struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []choice `json:"choices"`
	Usage   *usage   `json:"usage,omitempty"`
}

type choice struct {
	Index        int         `json:"index"`
	Message      chatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type errorResponse struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type failure struct {
	status  int
	kind    string
	message string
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

func decodeChatCompletion(data []byte, model, requestID string) (chatCompletion, error) {
	var backend chatCompletion
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&backend); err != nil {
		return chatCompletion{}, errors.New("invalid backend JSON response")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return chatCompletion{}, errors.New("backend response must contain one JSON object")
	}
	if len(backend.Choices) == 0 {
		return chatCompletion{}, errors.New("backend response has no choices")
	}
	for _, item := range backend.Choices {
		if item.Message.Role != "assistant" {
			return chatCompletion{}, errors.New("backend response contains a non-assistant choice")
		}
		switch item.FinishReason {
		case "stop", "length", "content_filter":
		default:
			return chatCompletion{}, errors.New("backend response contains an unsupported finish reason")
		}
	}

	// Construct a new response rather than forwarding backend fields. In
	// particular, backend model names, IDs, and extension fields may contain
	// local paths and must not cross the scheduler boundary.
	created := backend.Created
	if created <= 0 {
		created = time.Now().Unix()
	}
	return chatCompletion{
		ID:      "chatcmpl-" + requestID,
		Object:  "chat.completion",
		Created: created,
		Model:   model,
		Choices: backend.Choices,
		Usage:   backend.Usage,
	}, nil
}
