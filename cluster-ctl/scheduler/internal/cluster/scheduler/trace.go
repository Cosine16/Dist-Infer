package scheduler

import (
	"slices"
	"time"
)

// TraceSummary identifies a chat attempt within one scheduler session.
// TraceID also contains the random process session to distinguish reused IDs.
// Started is UTC. ElapsedUS measures monotonic microseconds since receipt.
// Outcome remains "processing" until admission or execution has concluded.
type TraceSummary struct {
	ID        string    `json:"id"`
	TraceID   string    `json:"trace_id"`
	Model     string    `json:"model"`
	Started   time.Time `json:"started"`
	Outcome   string    `json:"outcome"`
	ElapsedUS int64     `json:"elapsed_us"`
}

// Candidate describes a public instance immediately before reservation.
// Available is the health gate. InFlight counts occupied slots across models.
// Reason records whether this candidate was inspected, skipped or selected.
type Candidate struct {
	Instance  string `json:"instance"`
	Available bool   `json:"available"`
	Capacity  int    `json:"capacity"`
	InFlight  int    `json:"in_flight"`
	Reason    string `json:"reason"`
}

// Step is a stage boundary timed from receipt. Decision steps carry the
// first instance at the round-robin cursor and candidates in traversal order.
// Reason describes the queue or selection policy when applicable.
type Step struct {
	Cursor     string      `json:"cursor,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
	Reason     string      `json:"reason,omitempty"`
	Stage      string      `json:"stage"`
	ElapsedUS  int64       `json:"elapsed_us"`
}

// Trace contains chronological steps with at most two decisions. Retries
// counts unsuccessful capacity rechecks while queued. Truncated indicates
// omitted candidates or shortened labels. Treat snapshots as read-only.
type Trace struct {
	TraceSummary
	DebugWaitUS   int64  `json:"debug_wait_us"`
	Retries       int    `json:"unsuccessful_rechecks"`
	Truncated     bool   `json:"truncated"`
	Steps         []Step `json:"steps"`
	start         time.Time
	blockedByFIFO bool
}

func (t *Trace) step(stage string) *Step {
	if t == nil {
		return nil
	}
	t.Steps = append(t.Steps, Step{Stage: stage, ElapsedUS: time.Since(t.start).Microseconds()})
	return &t.Steps[len(t.Steps)-1]
}

// BeginTrace runs before parsing. The ID must be unique for the lifetime of
// this dispatch state; traceID must also distinguish other process sessions.
// Only configured labels may be attached later.
func (d *DispatchState) BeginTrace(id, traceID string, start time.Time) {
	t := &Trace{TraceSummary: TraceSummary{ID: id, TraceID: traceID, Started: start.UTC(), Outcome: "processing"}, start: start, Steps: []Step{{Stage: "received"}}}
	t.step("validation")
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.traces == nil {
		d.traces = make(map[string]*Trace)
	}
	d.traces[id] = t
}

// FinishTrace archives one active request before writing to the client.
// Call exactly once per [DispatchState.BeginTrace], with a public outcome code.
// Only time spent held for manual intervention is returned.
func (d *DispatchState) FinishTrace(id, outcome string) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.traces[id]
	terminal := t.step("finished")
	if t.blockedByFIFO && (outcome == "instance_busy" || outcome == "queue_full") {
		terminal.Reason = "fifo"
	}
	t.Outcome = outcome
	t.ElapsedUS = terminal.ElapsedUS
	if len(d.history) == 128 {
		oldest := d.history[0]
		delete(d.traces, oldest)
		d.history = d.history[1:]
		if len(d.evicted) == 256 {
			d.evicted = d.evicted[1:]
		}
		d.evicted = append(d.evicted, oldest)
	}
	d.history = append(d.history, id)
	return time.Duration(t.DebugWaitUS) * time.Microsecond
}

// RecentRequests returns the last 128 completed attempts, newest first.
func (d *DispatchState) RecentRequests() []TraceSummary {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows := make([]TraceSummary, len(d.history))
	for index, id := range d.history {
		rows[len(rows)-1-index] = d.traces[id].TraceSummary
	}
	return rows
}

// LookupTrace returns a snapshot with immutable candidates, or "evicted"
// for the last 256 removals and "not_found" for unknown IDs or active debug
// holds. The latter become visible again when the hold ends.
func (d *DispatchState) LookupTrace(id string) (Trace, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.traces[id]
	if d.debug.held[id] != nil {
		return Trace{}, "not_found"
	}
	if t == nil {
		if slices.Contains(d.evicted, id) {
			return Trace{}, "evicted"
		}
		return Trace{}, "not_found"
	}
	snapshot := *t
	snapshot.Steps = slices.Clone(t.Steps)
	if t.Outcome == "processing" {
		snapshot.ElapsedUS = time.Since(t.start).Microseconds()
	}
	return snapshot, ""
}

// Hold d.mu throughout sampling. Capture occupancy before incrementing the
// winner's counter. Preserve the winner or pinned target at offset focus,
// even on rejection. Published candidate slices are never mutated.
func (d *DispatchState) decisionLocked(t *Trace, q *modelQueueState, target string, focus int, reason string) {
	if t == nil {
		return
	}
	s := t.step("decision")
	s.Reason = reason
	count := len(q.mappings)
	if count == 0 {
		return
	}
	s.Cursor = t.label(q.mappings[q.cursor%count].InstanceID)
	const limit = 32
	s.Candidates = make([]Candidate, 0, min(limit, count))
	selected := false
	for offset := 0; offset < count; offset++ {
		if offset == limit-1 && count > limit {
			t.Truncated = true
			offset = max(offset, focus)
		}
		id := q.mappings[(q.cursor+offset)%count].InstanceID
		i := d.byID[id]
		c := Candidate{Instance: t.label(id)}
		if i != nil {
			c.Available = i.available
			c.InFlight = i.inFlight
			c.Capacity = i.capacity
		}
		switch {
		case selected:
			c.Reason = "unchecked"
		case target != "" && id != target:
			c.Reason = "not_target"
		case !c.Available:
			c.Reason = "unavailable"
		case c.InFlight >= c.Capacity:
			c.Reason = "full"
		default:
			c.Reason = "selected"
			selected = true
		}
		s.Candidates = append(s.Candidates, c)
		if len(s.Candidates) == limit {
			break
		}
	}
}

func (t *Trace) label(id string) string {
	if len(id) > 256 {
		t.Truncated = true
		return id[:256] + "…"
	}
	return id
}
