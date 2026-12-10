package scheduler

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

const maxHealthResponseBodyBytes = 64 << 10

// HealthChecker owns the network side of health probing: one bounded GET per
// instance per round. Availability records live in the DispatchState bound by
// NewDispatchState; the checker only reads probe start versions and reports
// outcomes, so health updates, demotion, and queue dispatch stay atomic under
// the dispatch lock. Instances start unavailable; availability changes only
// through health probes and execution demotion.
//
// Probing runs only under the lifecycle given to Run: the caller owns the
// context, cancels it, and waits for Run to return. NewHandler never starts
// probing by itself.
type HealthChecker struct {
	interval time.Duration
	timeout  time.Duration
	client   *http.Client
	state    *DispatchState
}

// NewHealthChecker builds the probing side of health management for a
// validated configuration. The checker does not probe until Run is called,
// and it updates no availability until NewDispatchState binds it to the
// shared dispatch state.
func NewHealthChecker(cfg config.Config) *HealthChecker {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	return &HealthChecker{
		interval: cfg.HealthCheckInterval.Duration,
		timeout:  cfg.HealthCheckTimeout.Duration,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// bind attaches the dispatch state that owns availability records. It is
// called once by NewDispatchState before either side is used.
func (c *HealthChecker) bind(state *DispatchState) {
	c.state = state
}

// Run probes every instance immediately and then periodically, one sequential
// loop per instance so a slow instance never delays the others. It blocks
// until ctx is canceled and all probe loops have exited.
func (c *HealthChecker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, instance := range c.state.instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.loop(ctx, instance)
		}()
	}
	wg.Wait()
}

func (c *HealthChecker) loop(ctx context.Context, instance *instanceState) {
	c.probe(ctx, instance)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.probe(ctx, instance)
		}
	}
}

func (c *HealthChecker) probe(ctx context.Context, instance *instanceState) {
	if ctx.Err() != nil {
		return // polling lifecycle already canceled: leave availability untouched
	}
	started, ok := c.state.beginProbe(instance)
	if !ok {
		return
	}

	healthy := c.check(ctx, instance.healthURL)
	if ctx.Err() != nil {
		// The polling lifecycle was canceled mid-probe; shutdown must not
		// demote instances. A per-probe timeout leaves the parent ctx alive,
		// so that failure is still reported below as unavailable.
		c.state.abortProbe(instance)
		return
	}
	c.state.completeProbe(instance, started, healthy)
}

// check performs one bounded GET and accepts only llama.cpp's ready identity:
// a 2xx application/json response whose status field is exactly "ok". Reading
// the bounded body is part of the probe timeout, preventing an unrelated HTTP
// service or a stalled response from becoming available. Redirects are not
// followed, so a redirecting endpoint is unhealthy.
func (c *HealthChecker) check(ctx context.Context, healthURL string) bool {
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
