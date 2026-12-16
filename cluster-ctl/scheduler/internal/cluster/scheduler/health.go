package scheduler

import (
	"context"
	"sync"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

// HealthChecker coordinates health polling: one probe per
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
	check    func(context.Context, string) bool
	state    *DispatchState
}

// NewHealthChecker builds the probing side of health management for a
// validated configuration. The checker does not probe until Run is called,
// and it updates no availability until NewDispatchState binds it to the
// shared dispatch state. The supplied check must observe context cancellation.
func NewHealthChecker(cfg config.Config, check func(context.Context, string) bool) *HealthChecker {
	return &HealthChecker{interval: cfg.HealthCheckInterval.Duration, check: check}
}

// ProbeOnce runs one synchronous pass. An instance with an in-flight probe is skipped.
func (c *HealthChecker) ProbeOnce(ctx context.Context) {
	for _, instance := range c.state.instances {
		c.probe(ctx, instance)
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
