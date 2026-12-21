package manager

import (
	"net"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"time"
)

func Allowed(c Config) bool {
	switch c.DeviceKind {
	case "", "pc", "server", "board":
	default:
		return false
	}
	host, port, e := net.SplitHostPort(c.Listen)
	listenPort, parseErr := strconv.Atoi(port)
	if parseErr != nil || listenPort < 1024 || listenPort > 65535 || listenPort == c.FitPort {
		return false
	}
	if e != nil || !c.AllowHTTP && (!net.ParseIP(host).IsLoopback() && c.Certificate == "" || !net.ParseIP(c.Bind).IsLoopback()) {
		return false
	}
	if !segment.MatchString(c.Id) || c.FitPort < 1024 || c.FitPort > 65535 || net.ParseIP(c.Bind) == nil {
		return false
	}
	if c.Server == "" {
		return true
	}
	u, e := url.Parse(c.Server)
	return e == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || c.AllowHTTP))
}
func (m *Manager) cluster() {
	if m.cfg.Server == "" {
		return
	}
	for m.ctx.Err() == nil {
		m.syncNode()
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-time.After(10 * time.Second):
		}
	}
}
func (m *Manager) syncNode() bool {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	c := m.cfg
	if c.Server == "" {
		return true
	}
	base := c.Server + "/api/v1/nodes/"
	token := os.Getenv("MANAGER_TOKEN")
	send := func(path string, body, out any) error {
		return exchange(m.ctx, "POST", base+c.Id+"/"+path, token, body, out)
	}
	kind := c.DeviceKind
	if kind == "" {
		kind = "server"
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			kind = "pc"
		}
	}
	report := map[string]any{"kind": kind, "arch": runtime.GOARCH, "cpus": runtime.NumCPU()}
	if !m.joined || send("heartbeat", report, nil) != nil {
		_, port, _ := net.SplitHostPort(c.Listen)
		p, _ := strconv.Atoi(port)
		if exchange(m.ctx, "POST", base+"register", os.Getenv("CLUSTER_JOIN_TOKEN"), map[string]any{"id": c.Id, "port": p, "tls": c.Certificate != "", "token": token}, nil) != nil {
			return false
		}
		m.joined = true
		if send("heartbeat", report, nil) != nil {
			return false
		}
	}
	m.Lock()
	rows := []map[string]any{}
	params := url.Values{}
	for _, i := range m.Instances {
		if i.Status == "running" && i.Schedulable && i.Active != nil {
			rows = append(rows, map[string]any{"id": i.Id, "port": i.Port, "publicModel": i.PublicModel, "capacity": i.Active.Startup.Parallel})
		} else if i.Schedulable && i.Desired {
			params.Add("unavailable", i.PublicModel)
		}
	}
	m.Unlock()
	var result struct{ Busy int }
	path := "sync"
	if len(params) > 0 {
		path += "?" + params.Encode()
	}
	return send(path, rows, &result) == nil && result.Busy == 0
}
