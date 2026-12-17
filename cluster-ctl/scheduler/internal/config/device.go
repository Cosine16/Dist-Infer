package config

import "errors"

// Device groups inference instances on one physical host. Parent names an
// earlier device. StreamStatusURL is private and never sent to the browser.
type Device struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Kind            string   `json:"kind"`
	Tags            []string `json:"tags"`
	Instances       []string `json:"instances"`
	Parent          string   `json:"parent"`
	Link            string   `json:"link"`
	StreamStatusURL string   `json:"stream_status_url"`
}

func (c Config) validateDevices() error {
	if len(c.Monitor.Devices) == 0 {
		return nil
	}
	remaining := map[string]bool{}
	for _, i := range c.Instances {
		remaining[i.ID] = true
	}
	seen := map[string]bool{}
	for _, d := range c.Monitor.Devices {
		if !validInstanceID(d.ID) || seen[d.ID] || d.Label == "" || (d.Kind != "pc" && d.Kind != "board" && d.Kind != "server") {
			return errors.New("invalid or duplicate monitor device")
		}
		if d.Parent != "" && !seen[d.Parent] {
			return errors.New("device parent must precede child")
		}
		seen[d.ID] = true
		if d.StreamStatusURL != "" {
			if err := validateBackendURL("stream_status_url", d.StreamStatusURL); err != nil {
				return err
			}
		}
		for _, id := range d.Instances {
			if !remaining[id] {
				return errors.New("unknown or duplicate device instance")
			}
			delete(remaining, id)
		}
	}
	if len(remaining) > 0 {
		return errors.New("assign every backend to a device")
	}
	return nil
}
