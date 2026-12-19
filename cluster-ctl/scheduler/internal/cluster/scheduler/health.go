package scheduler

import "context"

// ObserveProbe brackets the discovery check with a health version so a late
// success cannot undo an execution failure. Unknown, draining and already
// probing instances are skipped. Cancellation preserves the previous verdict.
func (d *DispatchState) ObserveProbe(ctx context.Context, id string, check func() (bool, string)) {
	d.mu.Lock()
	instance := d.byID[id]
	d.mu.Unlock()
	if instance == nil || ctx.Err() != nil {
		return
	}
	started, ok := d.beginProbe(instance)
	if !ok {
		return
	}
	healthy, model := check()
	if ctx.Err() != nil {
		d.abortProbe(instance)
		return
	}
	d.completeProbe(instance, started, healthy, model)
}
