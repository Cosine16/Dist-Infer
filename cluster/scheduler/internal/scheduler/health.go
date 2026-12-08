package scheduler

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

// HealthChecker owns one availability record per configured instance, shared
// by every model that maps to that instance. Instances start unavailable;
// availability changes only through health probes and execution demotion.
//
// Probing runs only under the lifecycle given to Run: the caller owns the
// context, cancels it, and waits for Run to return. NewHandler never starts
// probing by itself.
type HealthChecker struct {
	interval  time.Duration
	timeout   time.Duration
	client    *http.Client
	instances []*healthInstance
	byID      map[string]*healthInstance
}

type healthInstance struct {
	id        string
	healthURL string
	// probing enforces at most one in-flight check per instance.
	probing atomic.Bool
	mu      sync.Mutex
	// available gates dispatch; version counts demotions so that a probe
	// started before an execution failure cannot mark the instance healthy
	// after it (a stale success never overwrites a newer failure).
	available bool
	version   uint64
}

// NewHealthChecker builds the per-instance health state for a validated
// configuration. The checker does not probe until Run is called.
func NewHealthChecker(cfg config.Config) *HealthChecker {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	checker := &HealthChecker{
		interval: cfg.HealthCheckInterval.Duration,
		timeout:  cfg.HealthCheckTimeout.Duration,
		client: &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		byID: make(map[string]*healthInstance, len(cfg.Instances)),
	}
	for _, instance := range cfg.Instances {
		record := &healthInstance{id: instance.ID, healthURL: instance.HealthURL}
		checker.instances = append(checker.instances, record)
		checker.byID[instance.ID] = record
	}
	return checker
}

// Run probes every instance immediately and then periodically, one sequential
// loop per instance so a slow instance never delays the others. It blocks
// until ctx is canceled and all probe loops have exited.
func (c *HealthChecker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, instance := range c.instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.loop(ctx, instance)
		}()
	}
	wg.Wait()
}

func (c *HealthChecker) loop(ctx context.Context, instance *healthInstance) {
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

func (c *HealthChecker) probe(ctx context.Context, instance *healthInstance) {
	if ctx.Err() != nil {
		return // polling lifecycle already canceled: leave availability untouched
	}
	if !instance.probing.CompareAndSwap(false, true) {
		return
	}
	defer instance.probing.Store(false)

	instance.mu.Lock()
	started := instance.version
	instance.mu.Unlock()

	healthy := c.check(ctx, instance.healthURL)
	if ctx.Err() != nil {
		// The polling lifecycle was canceled mid-probe; shutdown must not
		// demote instances. A per-probe timeout leaves the parent ctx alive,
		// so that failure is still reported below as unavailable.
		return
	}

	instance.mu.Lock()
	defer instance.mu.Unlock()
	if healthy {
		if instance.version == started {
			instance.available = true
		}
		return
	}
	instance.available = false
	instance.version++
}

// check performs one bounded GET and treats only a 2xx status as healthy.
// The observation completes on the response headers and the body is closed
// unread: a stalled payload must not consume the health timeout or delay
// recovery. Redirects are not followed, so a redirecting endpoint is
// unhealthy.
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
	return response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices
}

// suspend demotes an instance after an execution connection failure or an
// executor timeout. Dispatch to it stays suspended until a health check that
// started after the failure succeeds; the version bump makes any older
// in-flight probe stale.
func (c *HealthChecker) suspend(instanceID string) {
	instance := c.byID[instanceID]
	if instance == nil {
		return
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	instance.available = false
	instance.version++
}

func (c *HealthChecker) available(instanceID string) bool {
	instance := c.byID[instanceID]
	if instance == nil {
		return false
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	return instance.available
}
