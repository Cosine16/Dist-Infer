package scheduler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
)

// optional distinguishes an absent field, an explicit null, and a present value.
// A plain pointer cannot preserve all three states: validation rejects null while
// forBackend still forwards present zero values such as temperature=0.
type optional[T any] struct {
	value T
	set   bool
	null  bool
}

func (o *optional[T]) UnmarshalJSON(data []byte) error {
	o.set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.null = true
		return nil
	}
	return json.Unmarshal(data, &o.value)
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string            `json:"model"`
	Messages    []chatMessage     `json:"messages"`
	MaxTokens   optional[int]     `json:"max_tokens"`
	Temperature optional[float64] `json:"temperature"`
}

type backendRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   *int          `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
}

type requestError struct {
	message string
}

func (e *requestError) Error() string { return e.message }

// decodeChatRequest enforces the public JSON boundary: known fields only, exactly
// one object, and supported values. Errors are reduced to safe public messages.
func decodeChatRequest(body io.Reader) (chatRequest, error) {
	var request chatRequest
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return chatRequest{}, publicDecodeError(err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		var maxErr *http.MaxBytesError
		if err != nil && errors.As(err, &maxErr) {
			return chatRequest{}, publicDecodeError(err)
		}
		return chatRequest{}, &requestError{message: "request body must contain exactly one JSON object"}
	}
	if err := request.validate(); err != nil {
		return chatRequest{}, err
	}
	return request, nil
}

func publicDecodeError(err error) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return &requestError{message: "request body exceeds the configured size limit"}
	}
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		field := strings.TrimPrefix(err.Error(), "json: unknown field ")
		return &requestError{message: fmt.Sprintf("request contains unknown or unsupported field %s", field)}
	}
	if errors.Is(err, io.EOF) {
		return &requestError{message: "request body must contain a JSON object"}
	}
	return &requestError{message: "request body must be valid JSON using the supported field types"}
}

func (r chatRequest) validate() error {
	if r.Model == "" {
		return &requestError{message: "model must be a non-empty string"}
	}
	if len(r.Messages) == 0 {
		return &requestError{message: "messages must contain at least one text message"}
	}
	for _, message := range r.Messages {
		switch message.Role {
		case "system", "user", "assistant":
		default:
			return &requestError{message: "message role must be system, user, or assistant"}
		}
		if message.Content == "" {
			return &requestError{message: "message content must be a non-empty string"}
		}
	}
	if r.MaxTokens.set {
		if r.MaxTokens.null || r.MaxTokens.value <= 0 {
			return &requestError{message: "max_tokens must be a positive integer"}
		}
	}
	if r.Temperature.set {
		value := r.Temperature.value
		if r.Temperature.null || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 2 {
			return &requestError{message: "temperature must be a number between 0 and 2"}
		}
	}
	return nil
}

// forBackend includes only options that were present in the validated request.
// Omitted options remain absent; present zero values are intentionally forwarded.
func (r chatRequest) forBackend(model string) backendRequest {
	request := backendRequest{Model: model, Messages: r.Messages}
	if r.MaxTokens.set {
		value := r.MaxTokens.value
		request.MaxTokens = &value
	}
	if r.Temperature.set {
		value := r.Temperature.value
		request.Temperature = &value
	}
	return request
}
