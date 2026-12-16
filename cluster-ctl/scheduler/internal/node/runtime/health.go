package runtime

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"time"
)

const maxHealthResponseBodyBytes = 64 << 10

// HealthProbe checks an already-running inference instance.
type HealthProbe struct {
	timeout time.Duration
	client  *http.Client
}

// NewHealthProbe creates a client for bounded, non-redirecting health checks.
func NewHealthProbe(timeout time.Duration) *HealthProbe {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &HealthProbe{
		timeout: timeout,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Check performs one bounded GET and accepts only llama.cpp's ready identity:
// a 2xx application/json response whose status field is exactly "ok". Reading
// the bounded body is part of the probe timeout, preventing an unrelated HTTP
// service or a stalled response from becoming available. Redirects are not
// followed, so a redirecting endpoint is unhealthy.
func (c *HealthProbe) Check(ctx context.Context, healthURL string) bool {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return false
	}
	response, err := c.client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	// Read one extra byte to distinguish an oversized response from an exact fit.
	body, err := io.ReadAll(io.LimitReader(response.Body, maxHealthResponseBodyBytes+1))
	if err != nil || len(body) > maxHealthResponseBodyBytes {
		return false
	}
	var health map[string]json.RawMessage
	if err := json.Unmarshal(body, &health); err != nil {
		return false
	}
	statusJSON, exists := health["status"]
	if !exists {
		return false
	}
	var status string
	return json.Unmarshal(statusJSON, &status) == nil && status == "ok"
}
