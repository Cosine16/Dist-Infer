package scheduler

import (
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
	"slices"
	"time"
)

type Managed struct {
	ID, URL, Model string
	Capacity       int
}

// Reconcile replaces only this node's mappings. Keep live leases attached
// to their original record until release, including during a graceful stop.
func (d *DispatchState) Reconcile(node string, rows []Managed, remove bool) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.managed == nil {
		d.managed = map[string][]Managed{}
	}
	old := d.managed[node]
	if remove {
		delete(d.managed, node)
	} else {
		d.managed[node] = slices.Clone(rows)
	}
	for _, r := range old {
		if i := d.byID[r.ID]; i == nil || i.owner != node {
			continue
		}
		q := d.queues[r.Model]
		if q == nil {
			continue
		}
		q.mappings = slices.DeleteFunc(q.mappings, func(b config.ModelBackend) bool { return b.InstanceID == r.ID })
	}
	for _, i := range d.instances {
		if i.owner == node {
			i.available = false
		}
	}
	for _, r := range rows {
		i := d.byID[r.ID]
		if i == nil {
			i = &instanceState{id: r.ID, owner: node, url: r.URL}
			d.byID[r.ID] = i
			d.instances = append(d.instances, i)
		}
		if i.owner != node {
			continue
		}
		if i.url != r.URL {
			if i.inFlight > 0 {
				continue
			}
			i = &instanceState{id: r.ID, owner: node, url: r.URL}
			d.byID[r.ID] = i
			for j, x := range d.instances {
				if x.id == i.id {
					d.instances[j] = i
				}
			}
		}
		i.available = true
		i.capacity = r.Capacity
		if len(i.probes) >= 24 {
			i.probes = i.probes[1:]
		}
		i.probes = append(i.probes, Probe{At: time.Now().UTC(), OK: true})
		q := d.queues[r.Model]
		if q == nil {
			q = &modelQueueState{capacity: config.DefaultQueueCapacity, timeout: config.DefaultQueueTimeout}
			d.queues[r.Model] = q
		}
		q.mappings = append(q.mappings, config.ModelBackend{InstanceID: r.ID, BackendModel: r.Model})
	}
	busy := 0
	d.instances = slices.DeleteFunc(d.instances, func(i *instanceState) bool {
		if i.owner != node || i.available {
			return false
		}
		if i.inFlight > 0 {
			busy += i.inFlight
			return false
		}
		delete(d.byID, i.id)
		return true
	})
	for k, q := range d.queues {
		if len(q.mappings) == 0 && len(q.entries) == 0 {
			delete(d.queues, k)
		}
	}
	d.dispatchAllLocked()
	return busy
}
