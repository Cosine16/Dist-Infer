package scheduler

import (
	"context"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

// Rejection describes a request that was not dispatched.
type Rejection struct{ Kind, Message string }

// InstanceStatus identifies a configured inference instance and its availability.
type InstanceStatus struct {
	InstanceID string
	Available  bool
}

// Dispatch selects an instance and holds its slot until execute returns.
// The callback runs without the state lock. A true result demotes the instance.
func (d *DispatchState) Dispatch(ctx context.Context, model string, execute func(config.Instance, string) bool) (time.Duration, *Rejection) {
	if _, exists := d.queues[model]; !exists {
		return 0, &Rejection{"model_not_found", "cluster model is not configured"}
	}
	reserved, waited, denied := d.acquire(ctx, model)
	if denied != nil {
		return waited, denied
	}
	if ctx.Err() != nil {
		d.release(reserved, false)
		return waited, canceledWait()
	}
	demote := false
	defer func() { d.release(reserved, demote) }()
	demote = execute(config.Instance{ID: reserved.instance.id, URL: reserved.instance.url}, reserved.backend)
	return waited, nil
}

// QueueDepth returns the number of requests currently waiting for model.
func (d *DispatchState) QueueDepth(model string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if queue := d.queues[model]; queue != nil {
		return len(queue.entries)
	}
	return 0
}
