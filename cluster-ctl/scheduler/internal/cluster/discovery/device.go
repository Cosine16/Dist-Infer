package discovery

import (
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

// Device describes a registered host using only public metadata.
type Device struct {
	Heartbeat        *Heartbeat `json:"heartbeat,omitempty"`
	ID               string     `json:"id"`
	Label            string     `json:"label"`
	Kind             string     `json:"kind"`
	Tags             []string   `json:"tags"`
	Parent           string     `json:"parent"`
	Link             string     `json:"link"`
	StreamConfigured bool       `json:"stream_configured"`
	Services         []Service  `json:"services"`
}

// Service lists public model aliases for one registered instance.
type Service struct {
	Instance string   `json:"instance"`
	Models   []string `json:"models"`
	Auto     bool     `json:"auto"`
}

// Only expose public device metadata and model aliases.
func register(cfg config.Config) []Device {
	devices := cfg.Monitor.Devices
	services := map[string]*Service{}
	for _, i := range cfg.Instances {
		services[i.ID] = &Service{Instance: i.ID, Auto: i.DiscoverLlama, Models: []string{}}
		if len(cfg.Monitor.Devices) == 0 {
			devices = append(devices, config.Device{ID: i.ID, Kind: "server", Label: i.ID, Instances: []string{i.ID}})
		}
	}
	for _, m := range cfg.Models {
		for _, b := range m.Backends {
			if s := services[b.InstanceID]; s != nil {
				s.Models = append(s.Models, m.ID)
			}
		}
	}
	views := []Device{}
	for _, d := range devices {
		v := Device{
			ID: d.ID, Label: d.Label, Kind: d.Kind,
			Tags: append([]string{}, d.Tags...), Parent: d.Parent, Link: d.Link,
			StreamConfigured: d.StreamStatusURL != "", Services: []Service{},
		}
		for _, id := range d.Instances {
			v.Services = append(v.Services, *services[id])
		}
		views = append(views, v)
	}
	return views
}

// Heartbeat describes the last accepted Manager report, independent of service health.
type Heartbeat struct {
	Seen   time.Time `json:"seen"`
	Status string    `json:"status"`
	Arch   string    `json:"arch,omitempty"`
	CPUs   int       `json:"cpus,omitempty"`
}
