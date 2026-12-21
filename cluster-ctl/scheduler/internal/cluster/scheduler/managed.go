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
func (d *DispatchState) Reconcile(node string, rows []Managed, unavailable []string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.knownModels == nil {
		d.knownModels = make(map[string][]string)
	}
	models := slices.Clone(unavailable)
	for _, row := range rows {
		models = append(models, row.Model)
	}
	d.knownModels[node] = models
	return d.reconcileLocked(node, rows)
}

// RegisterNode invalidates the previous endpoints. Keep the last inventory
// until the new Manager sends its first complete sync.
func (d *DispatchState) RegisterNode(node string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reconcileLocked(node, nil)
}

// ExpireNode withdraws routes without forgetting models during a temporary outage.
func (d *DispatchState) ExpireNode(node string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.withdrawNodeLocked(node)
}

// RemoveNode withdraws routes and forgets the node's model inventory.
func (d *DispatchState) RemoveNode(node string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.knownModels, node)
	d.withdrawNodeLocked(node)
}

// withdrawNodeLocked removes the node's advertised inventory while retaining
// knownModels. RemoveNode forgets that history; ExpireNode deliberately keeps it.
func (d *DispatchState) withdrawNodeLocked(node string) {
	old := d.managed[node]
	delete(d.managed, node)
	d.reconcileInstancesLocked(node, nil, old)
}

func (d *DispatchState) reconcileLocked(node string, rows []Managed) int {
	if d.managed == nil {
		d.managed = map[string][]Managed{}
	}
	old := d.managed[node]
	d.managed[node] = slices.Clone(rows)
	return d.reconcileInstancesLocked(node, rows, old)
}

func (d *DispatchState) reconcileInstancesLocked(node string, rows, old []Managed) int {
	for _, r := range old {
		if i := d.byID[r.ID]; i == nil || i.owner != node {
			continue
		}
		q := d.queues[r.Model]
		if q == nil {
			continue
		}
		q.mappings = slices.DeleteFunc(q.mappings, func(b config.ModelBackend) bool {
			return b.InstanceID == r.ID
		})
	}
	for _, i := range d.instances {
		if i.owner == node {
			i.available = false
			i.retired = true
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
		i.retired = false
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
			i.generation++
			busy += i.inFlight
			return false
		}
		return d.removeRetiredIfIdleLocked(i)
	})
	for k, q := range d.queues {
		if len(q.mappings) == 0 && len(q.entries) == 0 {
			delete(d.queues, k)
		}
	}
	d.dispatchAllLocked()
	return busy
}

// removeRetiredIfIdleLocked unindexes an instance after its final lease ends.
// The caller removes it from the instance slice, either directly or in a bulk sweep.
func (d *DispatchState) removeRetiredIfIdleLocked(instance *instanceState) bool {
	if !instance.retired || instance.inFlight != 0 || d.byID[instance.id] != instance {
		return false
	}
	delete(d.byID, instance.id)
	return true
}
