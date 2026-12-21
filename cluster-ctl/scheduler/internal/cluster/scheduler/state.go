// Package scheduler owns admission, dispatch, and instance availability.
package scheduler

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

// DispatchState owns the synchronized runtime view of every configured
// inference instance: current health, execution capacity, and the per-model
// waiting queues. One mutex serializes queue dequeue, instance reservation,
// result assignment, release, health updates, and demotion, so a health
// demotion and the selection of the next request are atomic relative to each
// other. No backend network operation ever runs while the mutex is held.
//
// The zero value is not usable; construct with NewDispatchState.
type DispatchState struct {
	debug       debugGate
	now         func() time.Time
	managed     map[string][]Managed
	knownModels map[string][]string // last full inventory per node, retained across lease expiry
	mu          sync.Mutex

	instances []*instanceState
	byID      map[string]*instanceState
	queues    map[string]*modelQueueState
	draining  bool
	events    []Event
	traces    map[string]*Trace
	history   []string
	evicted   []string
}

// instanceState is the runtime record of one configured instance. Capacity is
// shared by every model mapped to the instance; availability and the probe
// version implement the health gate from the same record.
type instanceState struct {
	owner      string
	generation uint64
	retired    bool // withdrawn while a lease is still running
	discovered string
	id         string
	url        string

	capacity  int
	inFlight  int
	available bool
	// healthVersion counts demotions so that a probe started before an
	// execution failure cannot mark the instance healthy after it (a stale
	// success never overwrites a newer failure).
	healthVersion uint64
	// probing enforces at most one in-flight check per instance.
	probing bool
	probes  []Probe
	jobs    []Job
	metrics instanceMetrics
}

// modelQueueState is the FIFO waiting queue of one public model. Entries are
// in arrival order; cursor is the round-robin position over the model's
// configured mappings, kept in config.Backends order.
type modelQueueState struct {
	mappings []config.ModelBackend
	capacity int
	timeout  time.Duration
	cursor   int
	entries  []*queueEntry
}

// queueEntry is one accepted request waiting for capacity. done is closed
// exactly once when the entry is assigned or woken by shutdown; result then
// records the assignment. Cancellation and expiration instead remove the
// entry from its queue under the same mutex, so assign-versus-cancel has
// exactly one winner and a canceled assigned-but-not-started request is
// impossible. Queue slices hold only unresolved entries.
type queueEntry struct {
	trace    *Trace
	ctx      context.Context
	deadline time.Time
	done     chan struct{}
	result   dispatchResult
	reserved *lease
}

type dispatchResult int

const (
	dispatchReserved dispatchResult = iota
	dispatchShuttingDown
	dispatchCanceled
	dispatchTimedOut
)

// lease is a reserved execution slot on one instance. Dispatch owns its release.
type lease struct {
	generation uint64
	instance   *instanceState
	backend    string
}

// executionResult is nil when a reservation ends before the callback completes.
type executionResult struct {
	completed time.Time
	elapsed   time.Duration
}

// NewDispatchState creates initially unavailable instances from a validated configuration.
func NewDispatchState(cfg config.Config) *DispatchState {
	state := &DispatchState{
		debug: debugGate{config: cfg.Debug, revision: 1},
		now:   time.Now,

		byID:   make(map[string]*instanceState, len(cfg.Instances)),
		queues: make(map[string]*modelQueueState, len(cfg.Models)),
	}
	for _, instance := range cfg.Instances {
		capacity := instance.MaxConcurrency
		if capacity < 1 {
			// Directly constructed fixtures may skip Load validation; treat a
			// missing value as the documented default instead of a zero slot.
			capacity = config.DefaultMaxConcurrency
		}
		record := &instanceState{
			id:  instance.ID,
			url: instance.URL,

			capacity: capacity,
		}
		state.instances = append(state.instances, record)
		state.byID[instance.ID] = record
	}
	for _, model := range cfg.Models {
		state.queues[model.ID] = &modelQueueState{
			mappings: slices.Clone(model.Backends),
			capacity: model.QueueCapacity,
			timeout:  model.QueueTimeout.Duration,
		}
	}

	return state
}

func (d *DispatchState) modelRejectionLocked(modelID string) *Rejection {
	queue := d.queues[modelID]
	if queue == nil || len(queue.mappings) == 0 {

		for _, models := range d.knownModels {
			if slices.Contains(models, modelID) {
				return &Rejection{"model_unavailable", "cluster model is temporarily unavailable"}
			}
		}
		return &Rejection{"model_not_found", "cluster model is not configured"}
	}
	return nil
}

// acquire reserves execution capacity for one request of the given public
// model, waiting in the model's FIFO queue when every mapped instance is
// unhealthy or at capacity. A withdrawn dynamic model has no routes:
// reject immediately, distinguishing temporary loss from explicit removal.
func (d *DispatchState) acquire(ctx context.Context, modelID, target string, trace *Trace) (*lease, time.Duration, *Rejection) {
	if ctx.Err() != nil {
		return nil, 0, canceledWait()
	}
	d.mu.Lock()
	if d.draining {
		d.mu.Unlock()
		return nil, 0, schedulerShuttingDown()
	}
	if rejection := d.modelRejectionLocked(modelID); rejection != nil {
		d.mu.Unlock()
		return nil, 0, rejection
	}
	queue := d.queues[modelID]
	targetIndex := -1
	if target != "" {
		targetIndex = slices.IndexFunc(queue.mappings, func(m config.ModelBackend) bool {
			return m.InstanceID == target
		})
		if targetIndex < 0 {
			d.mu.Unlock()
			return nil, 0, &Rejection{"model_not_found", "model unavailable on selected instance"}
		}
	}
	// Canceled or expired waiters whose handlers have not resumed yet must not
	// count as waiting: purge them under the same mutex, unlinking without
	// retaining stale slice pointers and completing each removed entry with the
	// authoritative result on done.
	d.purgeDeadLocked(queue, time.Now())
	if ctx.Err() != nil {
		d.mu.Unlock()
		return nil, 0, canceledWait()
	}
	enqueued := time.Now()
	// A request may take capacity immediately only when no earlier request is
	// still waiting; otherwise it queues behind them even if a slot is free.
	if len(queue.entries) == 0 {
		var reserved *lease
		if targetIndex >= 0 {
			offset := (targetIndex + len(queue.mappings) - queue.cursor%len(queue.mappings)) % len(queue.mappings)
			reserved = d.reserveMappingLocked(queue, targetIndex, trace, offset, "pinned")
		} else {
			reserved = d.reserveLocked(queue, trace, false)
		}
		if reserved != nil {
			d.mu.Unlock()
			return reserved, 0, nil
		}
	}
	if trace != nil && len(queue.entries) > 0 {
		trace.blockedByFIFO = true
	}
	// A pinned request must never block the shared FIFO behind a busy device.
	if target != "" {
		d.mu.Unlock()
		return nil, 0, &Rejection{"instance_busy", "selected instance is busy or unavailable"}
	}
	if len(queue.entries) >= queue.capacity {
		d.mu.Unlock()
		return nil, 0, queueFull()
	}
	if trace != nil {
		reason := "no_capacity"
		if trace.blockedByFIFO {
			reason = "fifo"
		}
		trace.step("queued").Reason = reason
	}
	entry := &queueEntry{
		trace:    trace,
		ctx:      ctx,
		deadline: enqueued.Add(queue.timeout),
		done:     make(chan struct{}),
	}
	queue.entries = append(queue.entries, entry)
	d.mu.Unlock()

	waited := func() time.Duration { return time.Since(enqueued) }
	timer := time.NewTimer(time.Until(entry.deadline))
	defer timer.Stop()
	select {
	case <-entry.done:
	case <-ctx.Done():
		if d.removeWaiting(queue, entry, dispatchCanceled) {
			return nil, waited(), canceledWait()
		}
		<-entry.done // another path won the race; its recorded result is authoritative
	case <-timer.C:
		if d.removeWaiting(queue, entry, dispatchTimedOut) {
			return nil, waited(), queueTimeout()
		}
		<-entry.done
	}
	switch entry.result {
	case dispatchShuttingDown:
		return nil, waited(), schedulerShuttingDown()
	case dispatchCanceled:
		return nil, waited(), canceledWait()
	case dispatchTimedOut:
		return nil, waited(), queueTimeout()
	}
	return entry.reserved, waited(), nil
}

// removeWaiting completes and unlinks a still-waiting entry under the mutex,
// routing through the shared clear-and-complete helper so the slice tail is
// cleared and done is closed exactly once. It reports false when the entry
// was already resolved (assigned, purged, or claimed by shutdown), in which
// case the caller follows the recorded result instead.
func (d *DispatchState) removeWaiting(queue *modelQueueState, entry *queueEntry, result dispatchResult) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for index, candidate := range queue.entries {
		if candidate == entry {
			d.completeRemovedLocked(queue, index, result)
			return true
		}
	}
	return false
}

// purgeDeadLocked completes and unlinks every queued entry whose caller
// canceled or whose absolute deadline passed, even when the entry's own
// handler has not resumed from its select yet. The caller must hold d.mu.
func (d *DispatchState) purgeDeadLocked(queue *modelQueueState, now time.Time) {
	live := queue.entries[:0]
	for _, entry := range queue.entries {
		switch {
		case entry.ctx.Err() != nil:
			entry.result = dispatchCanceled
			close(entry.done)
		case !now.Before(entry.deadline):
			entry.result = dispatchTimedOut
			close(entry.done)
		default:
			live = append(live, entry)
		}
	}
	// Clear the tail so removed entries are not retained through the slice.
	for index := len(live); index < len(queue.entries); index++ {
		queue.entries[index] = nil
	}
	queue.entries = live
}

// completeRemovedLocked unlinks one entry, already located at index, and
// completes it with the given result. The caller must hold d.mu.
func (d *DispatchState) completeRemovedLocked(queue *modelQueueState, index int, result dispatchResult) {
	entry := queue.entries[index]
	copy(queue.entries[index:], queue.entries[index+1:])
	queue.entries[len(queue.entries)-1] = nil
	queue.entries = queue.entries[:len(queue.entries)-1]
	entry.result = result
	close(entry.done)
}

// reserveLocked picks the next healthy instance with free capacity in
// round-robin order over the model's configured mappings and reserves one
// slot on it. It returns nil when no mapped instance can take work now.
func (d *DispatchState) reserveLocked(queue *modelQueueState, trace *Trace, queued bool) *lease {
	reason := "automatic"
	if queued {
		reason = "capacity_available"
	}
	count := len(queue.mappings)

	for offset := 0; offset < count; offset++ {
		index := (queue.cursor + offset) % count
		if reserved := d.reserveMappingLocked(queue, index, trace, offset, reason); reserved != nil {
			return reserved
		}
	}
	if !queued {
		d.decisionLocked(trace, queue, "", -1, reason)
	} else if trace != nil {
		// Repeated probes and unrelated releases can wake the same head indefinitely.
		trace.Retries++
	}
	return nil
}

// reserveMappingLocked reserves the instance at one already validated mapping.
func (d *DispatchState) reserveMappingLocked(queue *modelQueueState, index int, trace *Trace, offset int, reason string) *lease {
	mapping := queue.mappings[index]
	instance := d.byID[mapping.InstanceID]
	if reason == "pinned" {
		d.decisionLocked(trace, queue, mapping.InstanceID, offset, reason)
	}
	if instance == nil || !instance.available || instance.inFlight >= instance.capacity {
		return nil
	}
	if reason != "pinned" {
		d.decisionLocked(trace, queue, "", offset, reason)
	}
	// Automatic mappings resolve the model during the last successful probe.
	if mapping.BackendModel == "" {
		mapping.BackendModel = instance.discovered
	}
	instance.inFlight++
	queue.cursor = (index + 1) % len(queue.mappings)
	return &lease{instance: instance, backend: mapping.BackendModel, generation: instance.generation}
}

// release returns a lease, optionally demoting the instance first (the
// executor's failure decision), and then offers freed capacity to waiting
// requests. A non-nil execution records its outcome and duration exactly when
// its job is removed. Demotion and the next selection happen under the same
// mutex, so a demoted instance is never picked by the dispatch that follows.
func (d *DispatchState) release(reserved *lease, demote bool, event Event, execution *executionResult) {
	d.mu.Lock()
	defer d.mu.Unlock()
	instance := reserved.instance
	// A late failure from before withdrawal must not demote a renewed endpoint.
	demote = demote && reserved.generation == instance.generation
	if demote {
		instance.available = false
		instance.healthVersion++
	}
	removed := false
	instance.jobs = slices.DeleteFunc(instance.jobs, func(j Job) bool {
		if j.ID != event.ID {
			return false
		}
		removed = true
		return true
	})
	if removed && execution != nil {
		instance.metrics.record(event.Kind, *execution)
	}
	d.recordLocked(event)
	if demote {
		d.recordLocked(Event{Instance: instance.id, Kind: "demoted"})
	}
	instance.inFlight--
	if d.removeRetiredIfIdleLocked(instance) {
		d.instances = slices.DeleteFunc(d.instances, func(i *instanceState) bool {
			return i == instance
		})
	}
	d.dispatchAllLocked()
}

// dispatchAllLocked offers free capacity to waiting queues in FIFO order:
// each queue's earliest live entry is reserved first, and no entry may pass
// an earlier live entry of the same model.
func (d *DispatchState) dispatchAllLocked() {
	if d.draining {
		// Admission has stopped: no reservation may be made once draining,
		// whatever capacity a release or a late probe appears to free.
		return
	}
	for _, queue := range d.queues {
		for d.dispatchNextLocked(queue) {
		}
	}
}

// dispatchNextLocked assigns capacity to the earliest waiting entry that is
// still live. Entries whose caller canceled or whose queue deadline passed
// are completed and unlinked here, under the same mutex, so a dead waiter can
// never block the queue or be assigned capacity. It reports whether an entry
// was assigned.
func (d *DispatchState) dispatchNextLocked(queue *modelQueueState) bool {
	for index := 0; index < len(queue.entries); {
		entry := queue.entries[index]
		// Sample the clock at the current head: clearing dead waiters above may
		// take time, and a timestamp from before that sweep could misjudge the
		// live entry's absolute queue deadline.
		now := time.Now()
		switch {
		case entry.ctx.Err() != nil:
			d.completeRemovedLocked(queue, index, dispatchCanceled)
			continue
		case !now.Before(entry.deadline):
			d.completeRemovedLocked(queue, index, dispatchTimedOut)
			continue
		}
		reserved := d.reserveLocked(queue, entry.trace, true)
		if reserved == nil {
			return false
		}
		entry.reserved = reserved
		d.completeRemovedLocked(queue, index, dispatchReserved)
		return true
	}
	return false
}

// BeginShutdown stops admission and wakes every waiting request with 503
// scheduler_shutting_down. Reserved executions are not interrupted; the
// caller bounds their remaining time and cancels them separately.
func (d *DispatchState) BeginShutdown() {
	d.mu.Lock()
	if d.draining {
		d.mu.Unlock()
		return
	}
	d.draining = true
	d.stopDebugLocked("debug_shutdown")
	var woken []*queueEntry
	for _, queue := range d.queues {
		woken = append(woken, queue.entries...)
		queue.entries = nil
	}
	d.mu.Unlock()
	for _, entry := range woken {
		entry.result = dispatchShuttingDown
		close(entry.done)
	}
}

// available reports the health gate of one instance; unknown IDs are never
// available.
func (d *DispatchState) available(instanceID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	instance := d.byID[instanceID]
	return instance != nil && instance.available
}

// beginProbe marks one instance as being probed and returns the health
// version the probe started from. It reports false when a probe is already in
// flight.
func (d *DispatchState) beginProbe(instance *instanceState) (uint64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.draining || instance.probing {
		return 0, false
	}
	instance.probing = true
	return instance.healthVersion, true
}

// abortProbe clears the in-flight mark without touching availability; it is
// used when the polling lifecycle is canceled mid-probe.
func (d *DispatchState) abortProbe(instance *instanceState) {
	d.mu.Lock()
	defer d.mu.Unlock()
	instance.probing = false
}

// completeProbe applies one finished probe. A success marks the instance
// available only when no demotion happened after the probe started, and
// recovered capacity is offered to waiting queues; a failure demotes and
// bumps the version so older probes become stale.
func (d *DispatchState) completeProbe(instance *instanceState, started uint64, healthy bool, discovered string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	instance.probing = false
	if d.draining {
		// A probe that finishes after drain began must not change
		// availability or offer capacity: admission has stopped.
		return
	}
	if len(instance.probes) == 24 {
		instance.probes = slices.Delete(instance.probes, 0, 1)
	}
	instance.probes = append(instance.probes, Probe{At: time.Now().UTC(), OK: healthy})
	if healthy {
		if instance.healthVersion == started {
			instance.discovered = discovered
		}
		if instance.healthVersion == started && !instance.available {
			instance.available = true
			d.recordLocked(Event{Instance: instance.id, Kind: "available"})
			d.dispatchAllLocked()
		}
		return
	}
	if instance.available || len(instance.probes) == 1 {
		d.recordLocked(Event{Instance: instance.id, Kind: "probe_failed"})
	}
	instance.available = false
	instance.healthVersion++
}

func queueFull() *Rejection {
	return &Rejection{"queue_full", "the request queue for the cluster model is full"}
}

func queueTimeout() *Rejection {
	return &Rejection{"queue_timeout", "the request timed out waiting for inference capacity"}
}

func canceledWait() *Rejection {
	return &Rejection{"backend_unavailable", "the request was canceled while waiting for inference capacity"}
}

func schedulerShuttingDown() *Rejection {
	return &Rejection{"scheduler_shutting_down", "the scheduler is shutting down"}
}
