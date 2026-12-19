package scheduler

import (
	"slices"
	"time"
)

// Job identifies an execution attempt by process-local request ID and public model.
type Job struct {
	ID      string    `json:"id"`
	Model   string    `json:"model"`
	Started time.Time `json:"started"`
}

// Event records a health transition or dispatch outcome using public codes.
type Event struct {
	At       time.Time `json:"at"`
	Instance string    `json:"instance"`
	Kind     string    `json:"kind"`
	ID       string    `json:"id"`
	Model    string    `json:"model"`
}

// Probe records a completed check independently of the admission gate.
type Probe struct {
	At time.Time `json:"at"`
	OK bool      `json:"ok"`
}

// InstanceStatus exposes public labels and recent probes in chronological order.
type InstanceStatus struct {
	InstanceID string  `json:"instance_id"`
	Available  bool    `json:"available"`
	Capacity   int     `json:"capacity"`
	Probing    bool    `json:"probing"`
	Probes     []Probe `json:"probes"`
	Jobs       []Job   `json:"jobs"`
}

// Observation is a detached, consistent view of the dispatch state.
type Observation struct {
	Managed          map[string][]Managed `json:"-"`
	BackendInstances []InstanceStatus     `json:"backend_instances"`
	Events           []Event              `json:"events"`
	Waiting          map[string]int       `json:"waiting"`
	ObservedAt       time.Time            `json:"observed_at"`
	Ready            bool                 `json:"ready"`
}

// Observe copies bounded histories before callers encode them outside the lock.
func (d *DispatchState) Observe() Observation {
	d.mu.Lock()
	defer d.mu.Unlock()
	view := Observation{
		ObservedAt: time.Now().UTC(), Ready: !d.draining,
		Waiting:          map[string]int{},
		Events:           append([]Event{}, d.events...),
		BackendInstances: make([]InstanceStatus, 0, len(d.instances)),
	}
	view.Managed = map[string][]Managed{}
	for id, rows := range d.managed {
		view.Managed[id] = slices.Clone(rows)
	}
	for _, i := range d.instances {
		view.BackendInstances = append(view.BackendInstances, InstanceStatus{
			InstanceID: i.id, Available: i.available, Capacity: i.capacity, Probing: i.probing,
			Probes: append([]Probe{}, i.probes...), Jobs: append([]Job{}, i.jobs...),
		})
	}
	for model, q := range d.queues {
		view.Waiting[model] = len(q.entries)
	}
	return view
}

func (d *DispatchState) recordLocked(e Event) {
	e.At = time.Now().UTC()
	if len(d.events) == 100 {
		d.events = slices.Delete(d.events, 0, 1)
	}
	d.events = append(d.events, e)
}
