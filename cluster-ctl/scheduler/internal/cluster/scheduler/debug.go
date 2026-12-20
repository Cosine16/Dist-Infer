package scheduler

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

// All modifications use DispatchState.mu. Waiting on done never holds it.
type debugGate struct {
	config   config.DebugConfig
	enabled  bool
	revision uint64
	rule     string
	held     map[string]*hold
}

type hold struct {
	ctx             context.Context
	start, deadline time.Time
	done            chan struct{}
	result          string
}

// DebugCommand applies to exactly one observed revision of the session.
// Arm takes a public Model. Release and cancel take the held request ID.
type DebugCommand struct {
	Action   string `json:"action"`
	Revision uint64 `json:"revision"`
	ID       string `json:"id"`
	Model    string `json:"model"`
}

// DebugView is an admin-only snapshot. Rule is empty unless armed. Revision
// changes on every transition, including timeouts and automatic captures.
type DebugView struct {
	Enabled   bool        `json:"enabled"`
	Revision  uint64      `json:"revision"`
	Rule      string      `json:"rule"`
	Capacity  int         `json:"capacity"`
	TimeoutMS int64       `json:"timeout_ms"`
	Waiting   []DebugWait `json:"waiting"`
}

// DebugWait identifies a one-shot match by public model. Durations are
// measured on the scheduler and do not depend on the browser wall clock.
type DebugWait struct {
	ID          string `json:"id"`
	Model       string `json:"model"`
	WaitMS      int64  `json:"wait_ms"`
	RemainingMS int64  `json:"remaining_ms"`
	Steps       []Step `json:"steps"`
}

// Debug returns a detached view, optionally applying an authorized command
// atomically. Empty result means success. Conflicts never replay a command.
func (d *DispatchState) Debug(cmd *DebugCommand) (DebugView, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	g := &d.debug
	d.pruneDebugLocked()
	if cmd != nil {
		if !g.config.Enabled || d.draining || cmd.Revision != g.revision {
			return DebugView{}, "conflict"
		}
		switch cmd.Action {
		case "enable":
			if g.enabled {
				return DebugView{}, "conflict"
			}
			g.enabled = true
			g.revision++
		case "disarm":
			if g.rule == "" {
				return DebugView{}, "conflict"
			}
			g.rule = ""
			g.revision++
		case "disable":
			if !g.enabled {
				return DebugView{}, "conflict"
			}
			d.stopDebugLocked("debug_canceled")
		case "arm":
			if !g.enabled || g.rule != "" {
				return DebugView{}, "conflict"
			}
			if d.queues[cmd.Model] == nil {
				return DebugView{}, "unknown_model"
			}
			g.rule = cmd.Model
			g.revision++
		case "release", "cancel":
			result := "debug_canceled"
			if cmd.Action == "release" {
				result = "debug_released"
			}
			if !d.resolveDebugLocked(cmd.ID, result) {
				return DebugView{}, "conflict"
			}
		default:
			return DebugView{}, "invalid_command"
		}
	}
	v := DebugView{Enabled: g.enabled, Revision: g.revision, Rule: g.rule, Capacity: g.config.Capacity, TimeoutMS: g.config.Timeout.Milliseconds(), Waiting: []DebugWait{}}
	now := time.Now()
	for id, h := range g.held {
		t := d.traces[id]
		v.Waiting = append(v.Waiting, DebugWait{ID: id, Model: t.Model, WaitMS: now.Sub(h.start).Milliseconds(), RemainingMS: max(0, h.deadline.Sub(now).Milliseconds()), Steps: slices.Clone(t.Steps)})
	}
	// Keep actions attached to stable rows across refreshes.
	slices.SortFunc(v.Waiting, func(a, b DebugWait) int {
		if order := g.held[a.ID].start.Compare(g.held[b.ID].start); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return v, ""
}

func (d *DispatchState) stopDebugLocked(reason string) {
	g := &d.debug
	g.rule = ""
	g.enabled = false
	g.revision++
	for id := range g.held {
		d.resolveDebugLocked(id, reason)
	}
}

// The handler goroutine may not have resumed when its deadline passes.
func (d *DispatchState) pruneDebugLocked() {
	now := time.Now()
	for id, h := range d.debug.held {
		if h.ctx.Err() != nil || !now.Before(h.deadline) {
			d.resolveDebugLocked(id, "debug_timeout")
		}
	}
}

// captureLocked consumes the one-shot rule before another request can match.
func (d *DispatchState) captureLocked(ctx context.Context, id, model string, t *Trace) (*hold, *Rejection) {
	g := &d.debug
	if !g.enabled || g.rule != model || d.draining || t == nil || ctx.Err() != nil {
		return nil, nil
	}
	g.rule = ""
	g.revision++
	d.pruneDebugLocked()
	t.step("debug_hit")
	if len(g.held) >= g.config.Capacity {
		return nil, &Rejection{"debug_queue_full", "debug waiting queue is full"}
	}
	now := time.Now()
	h := &hold{ctx: ctx, start: now, deadline: now.Add(g.config.Timeout.Duration), done: make(chan struct{})}
	if g.held == nil {
		g.held = make(map[string]*hold)
	}
	g.held[id] = h
	return h, nil
}

// The first removal wins. A late command cannot beat an elapsed deadline
// just because the waiting goroutine has not resumed yet.
func (d *DispatchState) resolveDebugLocked(id, requested string) bool {
	g := &d.debug
	h := g.held[id]
	if h == nil {
		return false
	}
	now := time.Now()
	result := requested
	if h.ctx.Err() != nil {
		result = "debug_disconnected"
	} else if !now.Before(h.deadline) {
		result = "debug_timeout"
	}
	delete(g.held, id)
	g.revision++
	t := d.traces[id]
	t.step(result)
	t.DebugWaitUS = now.Sub(h.start).Microseconds()
	h.result = result
	close(h.done)
	return result == requested
}

func (d *DispatchState) waitDebug(id string, h *hold) *Rejection {
	timer := time.NewTimer(time.Until(h.deadline))
	defer timer.Stop()
	select {
	case <-h.done:
	case <-timer.C:
		d.mu.Lock()
		d.resolveDebugLocked(id, "debug_timeout")
		d.mu.Unlock()
	case <-h.ctx.Done():
		d.mu.Lock()
		d.resolveDebugLocked(id, "debug_disconnected")
		d.mu.Unlock()
	}
	switch h.result {
	case "debug_released":
		return nil
	case "debug_shutdown":
		return schedulerShuttingDown()
	case "debug_disconnected":
		return canceledWait()
	case "debug_timeout":
		return &Rejection{"debug_timeout", "debug wait expired"}
	default:
		return &Rejection{"debug_canceled", "debug wait canceled"}
	}
}
