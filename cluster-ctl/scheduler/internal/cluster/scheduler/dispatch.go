package scheduler

import (
	"context"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

// Rejection describes a request that was not dispatched.
type Rejection struct{ Kind, Message string }

// Outcome separates caller cancellation from its compatible HTTP error
// kind. Unknown models and invalid targets are validation failures.
func (r *Rejection) Outcome() string {
	switch r.Kind {
	case "backend_unavailable":
		return "canceled"
	case "model_not_found":
		return "validation_rejected"
	default:
		return r.Kind
	}
}

// Dispatch selects an instance and holds its slot until execute returns.
// The callback runs without the state lock. The callback returns a demotion decision and a public outcome code.
// Once any debug hold ends, a nonempty target pins execution and rejects
// immediately if capacity is unavailable.
// requestID must be unique throughout the lifetime of this dispatch state.
func (d *DispatchState) Dispatch(ctx context.Context, requestID, model, target string, execute func(config.Instance, string) (bool, string)) (time.Duration, *Rejection) {
	d.mu.Lock()
	if rejection := d.modelRejectionLocked(model); rejection != nil {
		d.mu.Unlock()
		return 0, rejection
	}
	trace := d.traces[requestID]
	if trace != nil {
		trace.Model = trace.label(model)
	}
	// Only a valid target may consume a one-shot debug rule. Admission checks again after any hold.
	if target != "" && d.debug.enabled && d.debug.rule == model {
		found := false
		for _, m := range d.queues[model].mappings {
			if m.InstanceID == target {
				found = true
				break
			}
		}
		if !found {
			d.mu.Unlock()
			return 0, &Rejection{"model_not_found", "model unavailable on selected instance"}
		}
	}
	hold, rejected := d.captureLocked(ctx, requestID, model, trace)
	d.mu.Unlock()
	if rejected != nil {
		return 0, rejected
	}
	if hold != nil {
		if rejected := d.waitDebug(requestID, hold); rejected != nil {
			return 0, rejected
		}
	}
	reserved, waited, denied := d.acquire(ctx, model, target, trace)
	event := Event{ID: requestID, Model: model}
	if denied != nil {
		if denied.Kind == "model_not_found" {
			return waited, denied
		}
		event.Kind = denied.Outcome()
		d.mu.Lock()
		d.recordLocked(event)
		d.mu.Unlock()
		return waited, denied
	}
	if ctx.Err() != nil {
		event.Kind = "canceled"
		d.release(reserved, false, event, nil)
		return waited, canceledWait()
	}
	i := reserved.instance
	event.Instance = i.id
	event.Kind = "internal_error"
	d.mu.Lock()
	trace.step("dispatched")
	i.jobs = append(i.jobs, Job{ID: requestID, Model: model, Started: time.Now().UTC()})
	d.mu.Unlock()
	demote := false
	started := d.now()
	var execution *executionResult
	defer func() {
		d.release(reserved, demote, event, execution)
	}()
	demote, event.Kind = execute(config.Instance{ID: reserved.instance.id, URL: reserved.instance.url}, reserved.backend)
	completed := d.now()
	execution = &executionResult{completed: completed, elapsed: completed.Sub(started)}
	d.mu.Lock()
	trace.step("executed")
	d.mu.Unlock()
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
