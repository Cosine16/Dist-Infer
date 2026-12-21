package manager

import (
	"bytes"
	"context"
	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/inference"
	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/profiles"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync/atomic"
	"time"
)

func (m *Manager) endpoint(i Instance) string {
	host := m.cfg.Bind
	if host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	if host == "::" {
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(i.Port))
}
func (m *Manager) healthy(i Instance) bool {
	var v struct{ Status string }
	ctx, cancel := context.WithTimeout(m.ctx, 2*time.Second)
	defer cancel()
	return exchange(ctx, "GET", m.endpoint(i)+"/health", "", nil, &v) == nil && v.Status == "ok"
}
func (m *Manager) action(i Instance, action string, force bool) (Task, error) {
	p := m.Profiles[i.ProfileId]
	model := m.Models[p.ModelId]
	if action == "start" {
		if i.Status != "stopped" && i.Status != "failed" {
			return Task{}, conflict
		}
		if info, e := os.Lstat(m.modelPath(model.File)); e != nil || !info.Mode().IsRegular() {
			return Task{}, missing
		}
		if _, e := exec.LookPath(m.binary("llama-server")); e != nil {
			return Task{}, missing
		}
		l, e := net.Listen("tcp", net.JoinHostPort(m.cfg.Bind, strconv.Itoa(i.Port)))
		if e != nil {
			return Task{}, conflict
		}
		l.Close()
		if !force && m.risky(model.Size, p) {
			return Task{}, risk
		}
	} else if i.Status != "running" && i.Status != "unhealthy" {
		return Task{}, conflict
	}
	i.Desired = action != "stop"
	if action == "start" {
		m.transition(i, "starting")
	} else {
		m.transition(i, "draining")
	}
	return m.job(Task{Id: ID(), Type: "instance." + action, InstanceId: i.Id}, func(ctx context.Context) error {
		if action != "start" {
			deadline := time.Now().Add(30 * time.Second)
			for !force && time.Now().Before(deadline) && ctx.Err() == nil {
				if m.syncNode() {
					break
				}
				time.Sleep(300 * time.Millisecond)
			}
			m.Lock()
			cmd := m.processes[i.Id]
			done := m.done[i.Id]
			m.transition(i, "stopping")
			m.Unlock()
			if cmd != nil {
				cmd.Process.Kill()
				<-done
			}
			m.Lock()
			i.Active = nil
			delete(m.processes, i.Id)
			if action == "stop" {
				m.transition(i, "stopped")
				m.Unlock()
				return nil
			}
			m.transition(i, "starting")
			m.Unlock()
		}
		return m.launch(ctx, i, p, model, 0)
	}), nil
}

// Keep only enough overlap to recognize a diagnostic split across pipe writes.
// Never forward process output to a task, log or API response.
type startupDiagnostics struct {
	ready   atomic.Bool
	tail    []byte
	corrupt bool
}

func (d *startupDiagnostics) Write(p []byte) (int, error) {
	n := len(p)
	if d.ready.Load() || d.corrupt {
		return n, nil
	}
	const marker = "not within the file bounds"
	const incomplete = "model is corrupted or incomplete"
	data := append(d.tail, p...)
	d.corrupt = bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte(incomplete))
	const overlap = max(len(marker), len(incomplete)) - 1
	d.tail = append(d.tail[:0], data[max(0, len(data)-overlap):]...)
	return n, nil
}

func (d *startupDiagnostics) startupTimeoutFailure() error {
	return taskError("llama-server health check timed out during startup")
}

// Only read diagnostics after Wait has joined the stderr copier.
func (d *startupDiagnostics) earlyExitFailure() error {
	if d.corrupt {
		return taskError("GGUF model is corrupt or incomplete; verify checksum or download again")
	}
	return taskError("llama-server exited before becoming healthy")
}

// Each process has one Wait caller. Startup failure or the running-process
// watcher closes done after Wait completes so a drain can join the process.
func (m *Manager) launch(ctx context.Context, i Instance, p profiles.Profile, model Model, attempt int) error {
	cmd := exec.CommandContext(m.ctx, m.binary("llama-server"), inference.Arguments(m.modelPath(model.File), i.PublicModel, m.cfg.Bind, i.Port, p)...)
	cmd.Env = childEnv()
	var diagnostics startupDiagnostics
	cmd.Stderr = &diagnostics
	if e := cmd.Start(); e != nil {
		m.Lock()
		m.transition(i, "failed")
		m.Unlock()
		return taskError("could not start llama-server process")
	}
	m.Lock()
	m.processes[i.Id] = cmd
	done := make(chan struct{})
	m.done[i.Id] = done
	m.Unlock()
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	var startupErr error
	deadline := time.Now().Add(3 * time.Minute)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		select {
		case <-exited:
			startupErr = diagnostics.earlyExitFailure()
		case <-time.After(400 * time.Millisecond):
		}
		if startupErr != nil {
			break
		}
		if !m.healthy(i) {
			continue
		}
		diagnostics.ready.Store(true)
		i.Active = &p
		m.Lock()
		m.transition(i, "running")
		m.Unlock()
		m.workers.Add(1)
		go func() {
			defer m.workers.Done()
			for {
				select {
				case <-exited:
					m.Lock()
					cur := m.Instances[i.Id]
					close(done)
					if cur.Status == "draining" || cur.Status == "stopping" {
						m.Unlock()
						return
					}
					delete(m.processes, i.Id)
					cur.Active = nil
					if m.ctx.Err() == nil && cur.Desired && attempt < 2 {
						m.transition(cur, "starting")
						m.Unlock()
						time.Sleep(time.Second)
						m.launch(m.ctx, cur, p, model, attempt+1)
						return
					}
					m.transition(cur, "failed")
					m.save()
					m.Unlock()
					return
				case <-time.After(4 * time.Second):
					ok := m.healthy(i)
					m.Lock()
					cur := m.Instances[i.Id]
					if cur.Status == "running" && !ok {
						m.transition(cur, "unhealthy")
					} else if cur.Status == "unhealthy" && ok {
						m.transition(cur, "running")
					}
					m.Unlock()
				}
			}
		}()
		return nil
	}
	if startupErr == nil {
		cmd.Process.Kill()
		<-exited
		startupErr = diagnostics.startupTimeoutFailure()
	}
	m.Lock()
	delete(m.processes, i.Id)
	close(done)
	m.transition(i, "failed")
	m.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return startupErr
}
func (m *Manager) risky(size int64, p profiles.Profile) bool {
	for _, i := range m.Instances {
		if i.Active != nil || i.Status == "starting" {
			return true
		}
	}
	var sys struct {
		System struct {
			Free float64 `json:"available_ram_gb"`
			VRAM float64 `json:"gpu_available_gb"`
		}
	}
	ctx, cancel := context.WithTimeout(m.ctx, time.Second)
	defer cancel()
	if exchange(ctx, "GET", m.fit()+"system", "", nil, &sys) != nil {
		return true
	}
	if p.Startup.GpuLayers == 0 {
		sys.System.VRAM = 0
	}
	return float64(size) > 1e9*(sys.System.Free+sys.System.VRAM)
}
