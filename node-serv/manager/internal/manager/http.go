package manager

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var missing = errors.New("not found")
var risk = errors.New("capacity uncertain; confirm with force=true")

func decode(r *http.Request, v any) error {
	raw, e := io.ReadAll(r.Body)
	if e != nil || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}
func respond(w http.ResponseWriter, v any, e error) {
	code := 200
	if e != nil {
		switch e {
		case invalid:
			code = 400
		case missing:
			code = 404
		case conflict, risk:
			code = 409
		default:
			code = 502
			e = errors.New("dependency or storage failure")
		}
		v = map[string]string{"error": e.Error()}
	} else if t, ok := v.(Task); ok && t.Status == "running" {
		code = 202
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func (m *Manager) Handler(token string) http.Handler {
	mux := http.NewServeMux()
	for _, p := range []string{"GET /system", "GET /catalog", "GET /catalog/recommendations", "GET /catalog/{id}", "GET /catalog/{id}/variants", "POST /catalog/estimate", "POST /catalog/concurrency"} {
		mux.HandleFunc(strings.Replace(p, " /", " /api/v1/", 1), func(w http.ResponseWriter, r *http.Request) { v, e := m.catalog(r); respond(w, v, e) })
	}
	mux.HandleFunc("GET /api/v1/tasks/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for {
			m.Lock()
			b, _ := json.Marshal(list(m.Tasks))
			m.Unlock()
			if _, e := fmt.Fprintf(w, "data: %s\n\n", b); e != nil {
				return
			}
			http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-m.ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	})
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		m.Lock()
		v, e := m.resource(r)
		if e == nil && r.Method != "GET" {
			e = m.save()
		}
		m.Unlock()
		respond(w, v, e)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(401)
			return
		}
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if e != nil {
			w.WriteHeader(413)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		mux.ServeHTTP(w, r)
	})
}
func list[T any](items map[string]T) []T {
	a := make([]T, 0, len(items))
	for _, v := range items {
		a = append(a, v)
	}
	return a
}
func (m *Manager) resource(r *http.Request) (any, error) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	if len(parts) > 3 {
		return nil, missing
	}
	var id, action string
	if len(parts) > 1 {
		id = parts[1]
	}
	if len(parts) > 2 {
		action = parts[2]
	}
	op := r.Method + " " + parts[0]
	if id != "" {
		op += "/id"
	}
	if action != "" {
		op += "/" + action
	}
	switch op {
	case "GET health":
		return map[string]string{"status": "ok", "id": m.cfg.Id}, nil
	case "GET config":
		sources := map[string]bool{}
		for key := range m.cfg.Sources {
			sources[key] = true
		}
		return map[string]any{"id": m.cfg.Id, "listen": m.cfg.Listen, "bind": m.cfg.Bind, "sources": sources, "fitPort": m.cfg.FitPort, "server": m.cfg.Server}, nil
	case "PATCH config":
		var change struct {
			FitPort int
			Bind    string
		}
		if decode(r, &change) != nil || change.FitPort < 1024 || change.FitPort > 65535 || change.Bind != "127.0.0.1" && change.Bind != "0.0.0.0" {
			return nil, invalid
		}
		c := m.cfg
		c.FitPort = change.FitPort
		c.Bind = change.Bind
		for _, instance := range m.Instances {
			if instance.Port == change.FitPort {
				return nil, conflict
			}
		}
		if !Allowed(c) {
			return nil, invalid
		}
		return map[string]bool{"restartRequired": true}, Save(m.dir, c)
	case "GET dependencies":
		return m.Dependencies(), nil
	case "POST dependencies/id":
		if id == "install" {
			var b struct {
				Name    string
				Backend string
			}
			if decode(r, &b) != nil {
				return nil, invalid
			}
			return m.install(b.Name, b.Backend)
		}
	case "GET tasks":
		return list(m.Tasks), nil
	case "GET downloads":
		a := []Task{}
		for _, t := range m.Tasks {
			if t.Type == "model.download" {
				a = append(a, t)
			}
		}
		return a, nil
	case "POST downloads":
		var b struct{ Source, Repo, File, Catalog, Quant, Sha256 string }
		if decode(r, &b) != nil {
			return nil, invalid
		}
		return m.download(Task{Id: ID(), Type: "model.download", Source: b.Source, Repo: b.Repo, File: b.File, Catalog: b.Catalog, Quant: b.Quant, Sha256: b.Sha256})
	case "GET tasks/id", "GET downloads/id", "POST downloads/id/pause", "POST downloads/id/resume", "POST downloads/id/retry", "DELETE downloads/id":
		t, ok := m.Tasks[id]
		if !ok || parts[0] == "downloads" && t.Type != "model.download" {
			return nil, missing
		}
		if r.Method == "GET" {
			return &t, nil
		}
		if cancel := m.cancel[id]; cancel != nil {
			if t.ModelId != "" || action != "" && action != "pause" {
				return nil, conflict
			}
			cancel()
			t.Status = "canceling"
			if action == "pause" {
				t.Status = "pausing"
			}
			m.Tasks[id] = t
			return t, nil
		}
		if r.Method == "DELETE" {
			delete(m.Tasks, id)
			os.Remove(filepath.Join(m.dir, "downloads", id))
			return t, nil
		}
		if action == "resume" && t.Status == "paused" || action == "retry" && t.Status == "failed" {
			return m.download(t)
		}
		return nil, conflict
	case "GET models":
		return list(m.Models), nil
	case "POST models/id":
		if id == "import" {
			var b struct{ File, Catalog, Quant string }
			if decode(r, &b) != nil {
				return nil, invalid
			}
			return m.index(b.File, b.Catalog, b.Quant)
		}
		if id == "scan" {
			entries, e := os.ReadDir(m.modelPath(""))
			if e != nil {
				return nil, e
			}
			for _, f := range entries {
				m.index(f.Name(), "", "")
			}
			return list(m.Models), nil
		}
	case "GET models/id", "DELETE models/id":
		v, ok := m.Models[id]
		if !ok {
			return nil, missing
		}
		if r.Method == "DELETE" {
			for _, p := range m.Profiles {
				if p.ModelId == id {
					return nil, conflict
				}
			}
			if e := os.Remove(m.modelPath(v.File)); e != nil && !os.IsNotExist(e) {
				return nil, e
			}
			delete(m.Models, id)
		}
		return v, nil
	case "GET profiles":
		return list(m.Profiles), nil
	case "GET profiles/id", "POST profiles", "PATCH profiles/id", "DELETE profiles/id", "POST profiles/id/validate":
		p, ok := m.Profiles[id]
		if id != "" && !ok {
			return nil, missing
		}
		if action == "validate" {
			return map[string]bool{"valid": p.Valid(), "warning": m.risky(m.Models[p.ModelId].Size, p)}, nil
		}
		if r.Method == "GET" {
			return p, nil
		}
		if r.Method == "DELETE" {
			for _, i := range m.Instances {
				if i.ProfileId == id {
					return nil, conflict
				}
			}
			delete(m.Profiles, id)
			return p, nil
		}
		old := p.ModelId
		if decode(r, &p) != nil || !p.Valid() || m.Models[p.ModelId].Id == "" || old != "" && p.ModelId != old {
			return nil, invalid
		}
		if id == "" {
			id = ID()
		}
		p.Id = id
		m.Profiles[id] = p
		return p, nil
	case "GET instances":
		return list(m.Instances), nil
	case "POST instances", "PATCH instances/id", "GET instances/id", "DELETE instances/id", "GET instances/id/logs", "GET instances/id/metrics", "POST instances/id/start", "POST instances/id/stop", "POST instances/id/restart":
		i, ok := m.Instances[id]
		if id != "" && !ok {
			return nil, missing
		}
		if action == "logs" {
			return append([]string{}, i.Logs...), nil
		}
		if action == "metrics" {
			m.Unlock()
			metrics, err := m.metrics(i)
			m.Lock()
			return metrics, err
		}
		if action != "" {
			return m.action(i, action, r.URL.Query().Get("force") == "true")
		}
		if r.Method == "GET" {
			return i, nil
		}
		if i.Status != "" && i.Status != "stopped" && i.Status != "failed" {
			return nil, conflict
		}
		if r.Method == "DELETE" {
			delete(m.Instances, id)
			delete(m.done, id)
			return i, nil
		}
		var b struct {
			ProfileId, PublicModel string
			Port                   int
			Schedulable, AutoStart bool
		}
		b.ProfileId = i.ProfileId
		b.PublicModel = i.PublicModel
		b.Port = i.Port
		b.Schedulable = i.Schedulable
		b.AutoStart = i.AutoStart
		if decode(r, &b) != nil || m.Profiles[b.ProfileId].Id == "" || !segment.MatchString(b.PublicModel) || b.Port < 0 || b.Port > 65535 {
			return nil, invalid
		}
		used := map[int]bool{m.cfg.FitPort: true}
		for k, x := range m.Instances {
			if k != id {
				used[x.Port] = true
			}
		}
		if b.Port == 0 {
			b.Port = 18081
			for used[b.Port] {
				b.Port++
			}
		}
		if b.Port < 1024 || b.Port > 65535 || used[b.Port] {
			return nil, conflict
		}
		if id == "" {
			id = ID()
		}
		i.Id = id
		i.Port = b.Port
		i.AutoStart = b.AutoStart
		i.Schedulable = b.Schedulable
		i.PublicModel = b.PublicModel
		i.ProfileId = b.ProfileId
		i.Status = "stopped"
		m.Instances[id] = i
		return i, nil
	}
	return nil, missing
}
func (m *Manager) metrics(i Instance) (any, error) {
	if i.Status != "running" {
		return nil, conflict
	}
	req, _ := http.NewRequestWithContext(m.ctx, "GET", m.endpoint(i)+"/metrics", nil)
	res, e := local.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	data, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	out := []string{}
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(l, "llamacpp:") && !strings.Contains(l, "{") {
			out = append(out, l)
		}
	}
	return out, e
}
