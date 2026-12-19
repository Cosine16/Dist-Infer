package manager

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/bootstrap"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
func (m *Manager) binary(name string) string {
	if name == "llmfit" && m.cfg.Llmfit != "" {
		return m.cfg.Llmfit
	}
	if name == "llama-server" && m.cfg.LlamaServer != "" {
		return m.cfg.LlamaServer
	}
	root := filepath.Join(m.dir, "bin", name)
	var found string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e == nil && d.Type().IsRegular() && d.Name() == exe(name) {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	if found != "" {
		return found
	}
	return exe(name)
}
func (m *Manager) Dependencies() map[string]bool {
	result := map[string]bool{}
	for _, name := range []string{"llmfit", "llama-server"} {
		_, e := exec.LookPath(m.binary(name))
		result[name] = e == nil
	}
	return result
}

// Bootstrap installs missing tools only; explicit binary paths take precedence.
func (m *Manager) Bootstrap(backend string) error {
	m.Lock()
	var ids []string
	for name, found := range m.Dependencies() {
		if found {
			continue
		}
		if name == "llmfit" && m.cfg.Llmfit != "" || name == "llama-server" && m.cfg.LlamaServer != "" {
			m.Unlock()
			return fmt.Errorf("%s configured binary unavailable", name)
		}
		task, e := m.install(name, backend)
		if e != nil {
			m.Unlock()
			return e
		}
		ids = append(ids, task.Id)
	}
	m.Unlock()
	m.workers.Wait()
	for _, id := range ids {
		if t := m.Tasks[id]; t.Status != "completed" {
			return fmt.Errorf("%s: %s", t.Type, t.Error)
		}
	}
	return nil
}
func (m *Manager) install(name, backend string) (Task, error) {
	if name != "llmfit" && name != "llama-server" || backend != "" && backend != "auto" && backend != "cpu" && backend != "vulkan" {
		return Task{}, invalid
	}
	if m.Dependencies()[name] || name == "llmfit" && m.cfg.Llmfit != "" || name == "llama-server" && m.cfg.LlamaServer != "" {
		return Task{}, conflict
	}
	for id, x := range m.Tasks {
		if m.cancel[id] != nil && x.Type == "install."+name {
			return Task{}, conflict
		}
	}
	return m.job(Task{Id: ID(), Type: "install." + name}, func(ctx context.Context) error {
		if backend == "" || backend == "auto" {
			backend = "cpu"
			if _, e := exec.LookPath("vulkaninfo"); e == nil && exec.CommandContext(ctx, "vulkaninfo", "--summary").Run() == nil {
				backend = "vulkan"
			}
		}
		repo, tag := "ggml-org/llama.cpp", "b13413"
		arch := "x64"
		if runtime.GOARCH == "arm64" {
			arch = "arm64"
		} else if runtime.GOARCH != "amd64" {
			return invalid
		}
		suffix := "-bin-ubuntu-" + arch + ".tar.gz"
		if backend == "vulkan" {
			suffix = "-bin-ubuntu-vulkan-" + arch + ".tar.gz"
		}
		if runtime.GOOS == "windows" {
			suffix = "-bin-win-" + backend + "-" + arch + ".zip"
		} else if runtime.GOOS != "linux" {
			return invalid
		}
		if name == "llmfit" {
			repo, tag = "AlexsJones/llmfit", "v1.1.26"
			suffix = "-x86_64-unknown-linux-gnu.tar.gz"
			if arch == "arm64" {
				suffix = "-aarch64-unknown-linux-gnu.tar.gz"
			}
			if runtime.GOOS == "windows" {
				suffix = "-x86_64-pc-windows-msvc.zip"
			}
		}
		for asset, digest := range bootstrap.ReleaseHashes {
			if !strings.HasSuffix(asset, suffix) {
				continue
			}
			target := "https://github.com/" + repo + "/releases/download/" + tag + "/" + asset
			tmp, e := os.MkdirTemp(filepath.Join(m.dir, "downloads"), "setup-")
			if e != nil {
				return e
			}
			defer os.RemoveAll(tmp)
			path := filepath.Join(tmp, "archive")
			f, e := os.Create(path)
			if e != nil {
				return e
			}
			defer f.Close()
			req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
			if e != nil {
				return e
			}
			res, e := (&http.Client{Timeout: 15 * time.Minute}).Do(req)
			if e != nil {
				return e
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				return taskError(fmt.Sprintf("release HTTP %d", res.StatusCode))
			}
			h := sha256.New()
			_, e = io.Copy(io.MultiWriter(f, h), res.Body)
			if e != nil || f.Close() != nil || fmt.Sprintf("%x", h.Sum(nil)) != digest {
				return invalid
			}
			out := filepath.Join(tmp, "out")
			if e = os.Mkdir(out, 0700); e != nil {
				return e
			}
			if runtime.GOOS == "windows" {
				if e = bootstrap.ExtractZip(path, out); e != nil {
					return taskError("ZIP extraction failed")
				}
			} else if e = exec.CommandContext(ctx, "tar", "-xf", path, "-C", out).Run(); e != nil {
				return taskError("tar extraction failed")
			}
			if e = os.Rename(out, filepath.Join(m.dir, "bin", name)); e != nil {
				return taskError("cannot publish dependency")
			}
			return nil
		}
		return missing
	}), nil
}
