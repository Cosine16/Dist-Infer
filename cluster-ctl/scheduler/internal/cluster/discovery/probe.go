package discovery

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxHealthResponseBodyBytes = 64 << 10

// healthProbe checks an already-running inference instance.
type healthProbe struct {
	timeout time.Duration
	client  *http.Client
}

// newHealthProbe creates a client for bounded, non-redirecting health checks.
func newHealthProbe(timeout time.Duration) *healthProbe {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &healthProbe{
		timeout: timeout,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// check accepts a ready JSON response from the configured health endpoint.
func (c *healthProbe) check(ctx context.Context, endpoint string) bool {
	var result map[string]any
	return c.read(ctx, endpoint, &result) && result["status"] == "ok"
}

// streamStatus distinguishes an explicit idle response from missing telemetry.
func (c *healthProbe) streamStatus(ctx context.Context, endpoint string) *bool {
	var result struct{ Streaming *bool }
	if !c.read(ctx, endpoint, &result) {
		return nil
	}
	return result.Streaming
}

// discoverLlama requires a llama.cpp server signature and one unambiguous
// model. The returned backend identifier must remain private.
func (c *healthProbe) discoverLlama(ctx context.Context, endpoint string) string {
	base, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	base.Path, base.RawPath = "", ""
	var props struct {
		Settings struct {
			Context int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		Slots int `json:"total_slots"`
	}
	var models struct{ Data []struct{ ID string } }
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if !c.read(ctx, base.JoinPath("/props").String(), &props) || props.Settings.Context <= 0 || props.Slots <= 0 ||
		!c.read(ctx, base.JoinPath("/v1/models").String(), &models) || len(models.Data) != 1 {
		return ""
	}
	return strings.TrimSpace(models.Data[0].ID)
}

// Bound every read, including the body, and never follow redirects.
func (c *healthProbe) read(ctx context.Context, healthURL string, target any) bool {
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
	return json.Unmarshal(body, target) == nil
}
