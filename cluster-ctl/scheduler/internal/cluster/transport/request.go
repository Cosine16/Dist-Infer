package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/node/runtime"
)

// optional distinguishes an absent field, an explicit null, and a present value.
// A plain pointer cannot preserve all three states: validation rejects null while
// toChatRequest still forwards present zero values such as temperature=0.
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

type chatRequest struct {
	TopK          optional[int]         `json:"top_k"`
	TopP          optional[float64]     `json:"top_p"`
	MinP          optional[float64]     `json:"min_p"`
	RepeatPenalty optional[float64]     `json:"repeat_penalty"`
	Seed          optional[int]         `json:"seed"`
	Model         string                `json:"model"`
	Messages      []runtime.ChatMessage `json:"messages"`
	MaxTokens     optional[int]         `json:"max_tokens"`
	Temperature   optional[float64]     `json:"temperature"`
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
	if r.TopK.null || r.TopP.null || r.MinP.null || r.RepeatPenalty.null || r.Seed.null || r.TopK.value < 0 || r.TopP.value < 0 || r.TopP.value > 1 || r.MinP.value < 0 || r.MinP.value > 1 || r.RepeatPenalty.value < 0 || r.Seed.value < -1 {
		return &requestError{message: "invalid sampling parameter"}
	}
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

// toChatRequest includes only options that were present in the validated request.
// Omitted options remain absent; present zero values are intentionally forwarded.
func (r chatRequest) toChatRequest() runtime.ChatRequest {
	request := runtime.ChatRequest{Model: r.Model, Messages: r.Messages}
	if r.TopK.set {
		request.TopK = &r.TopK.value
	}
	if r.TopP.set {
		request.TopP = &r.TopP.value
	}
	if r.MinP.set {
		request.MinP = &r.MinP.value
	}
	if r.RepeatPenalty.set {
		request.RepeatPenalty = &r.RepeatPenalty.value
	}
	if r.Seed.set {
		request.Seed = &r.Seed.value
	}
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
