// Package discovery registers configured devices and periodically discovers
// their running inference and streaming services.
package discovery

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

// Observer admits or skips a probe before network I/O. Implementations must
// support concurrent calls and run check synchronously at most once. The
// second result is the private model name for automatic mappings only.
type Observer interface {
	ObserveProbe(ctx context.Context, instanceID string, check func() (bool, string))
}

// Registry owns a fixed inventory and live stream observations. Construct it
// with New and run one polling lifecycle per registry.
type Registry struct {
	devices   []Device
	instances []config.Instance
	sources   map[string]string
	observer  Observer
	client    *healthProbe
	interval  time.Duration

	mu      sync.RWMutex
	streams map[string]*bool
}

// New registers all devices from a validated configuration without network I/O.
// The observer must cover the same instance IDs.
func New(cfg config.Config, observer Observer) *Registry {
	r := &Registry{
		devices:   register(cfg),
		instances: slices.Clone(cfg.Instances),
		sources:   map[string]string{},
		observer:  observer,
		client:    newHealthProbe(cfg.HealthCheckTimeout.Duration),
		interval:  cfg.HealthCheckInterval.Duration,
		streams:   map[string]*bool{},
	}
	for _, d := range cfg.Monitor.Devices {
		if d.StreamStatusURL != "" {
			r.sources[d.ID] = d.StreamStatusURL
		}
	}
	return r
}

// Snapshot contains detached public metadata and stream observations by
// device ID. A missing or nil stream value means unknown.
type Snapshot struct {
	Devices []Device         `json:"devices"`
	Streams map[string]*bool `json:"streams"`
}

// Snapshot can be called concurrently with polling. It never triggers I/O.
func (r *Registry) Snapshot() Snapshot {
	out := Snapshot{Devices: slices.Clone(r.devices), Streams: map[string]*bool{}}
	for i := range out.Devices {
		d := &out.Devices[i]
		d.Tags = slices.Clone(d.Tags)
		d.Services = slices.Clone(d.Services)
		for j := range d.Services {
			d.Services[j].Models = slices.Clone(d.Services[j].Models)
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for id, v := range r.streams {
		if v != nil {
			value := *v
			out.Streams[id] = &value
		} else {
			out.Streams[id] = nil
		}
	}
	return out
}

// ProbeOnce performs a synchronous pass over all registered services.
func (r *Registry) ProbeOnce(ctx context.Context) {
	for _, i := range r.instances {
		r.probe(ctx, i)
	}
	for id, endpoint := range r.sources {
		r.stream(ctx, id, endpoint)
	}
}

// Run probes immediately and then periodically. Each source runs independently.
// Cancellation waits for all workers to release their network requests.
func (r *Registry) Run(ctx context.Context) {
	var wg sync.WaitGroup
	start := func(poll func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			poll()
			ticker := time.NewTicker(r.interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					poll()
				}
			}
		}()
	}
	for _, i := range r.instances {
		start(func() { r.probe(ctx, i) })
	}
	for id, endpoint := range r.sources {
		start(func() { r.stream(ctx, id, endpoint) })
	}
	wg.Wait()
}

func (r *Registry) probe(ctx context.Context, i config.Instance) {
	if ctx.Err() != nil {
		return
	}
	r.observer.ObserveProbe(ctx, i.ID, func() (bool, string) {
		if !r.client.check(ctx, i.HealthURL) {
			return false, ""
		}
		if !i.DiscoverLlama {
			return true, ""
		}
		model := r.client.discoverLlama(ctx, i.URL)
		return model != "", model
	})
}

func (r *Registry) stream(ctx context.Context, id, endpoint string) {
	result := r.client.streamStatus(ctx, endpoint)
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() == nil {
		r.streams[id] = result
	}
}
