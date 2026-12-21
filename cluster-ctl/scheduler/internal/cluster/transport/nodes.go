package transport

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

type capabilities struct {
	Kind string `json:"kind"`
	Arch string `json:"arch,omitempty"`
	CPUs int    `json:"cpus,omitempty"`
}

func (c capabilities) valid() bool {
	switch c.Kind {
	case "board", "pc", "server":
		return label.MatchString(c.Arch) && c.CPUs >= 1 && c.CPUs <= 65536
	default:
		return false
	}
}

type member struct {
	capabilities
	Status            string `json:"status"`
	services          []discovery.Service
	ID                string    `json:"id"`
	Seen              time.Time `json:"seen"`
	Online            bool      `json:"online"`
	host, base, token string
}

type nodes struct {
	sync.Mutex
	now            func() time.Time
	stale, offline time.Duration
	members        map[string]member
	revoked        map[string]bool
	state          *scheduler.DispatchState
	admin, join    string
	insecure       bool
}

func Management(ctx context.Context, next *handler, cfg config.MonitorConfig) http.Handler {
	n := &nodes{
		members: map[string]member{}, revoked: map[string]bool{}, state: next.monitor.state,
		now: time.Now, stale: cfg.HeartbeatExpiry.Duration, offline: cfg.HeartbeatOffline.Duration,
		admin: os.Getenv("CLUSTER_ADMIN_TOKEN"), join: os.Getenv("CLUSTER_JOIN_TOKEN"),
		insecure: os.Getenv("CLUSTER_ALLOW_HTTP") == "1",
	}
	if len(n.admin) < 24 || len(n.join) < 24 || n.admin == n.join {
		return next
	}
	next.monitor.nodes = n
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				n.expire(now)
			}
		}
	}()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/nodes" && !strings.HasPrefix(r.URL.Path, "/api/v1/nodes/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if e != nil {
			w.WriteHeader(413)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		n.serve(w, r)
	})
}

func (n *nodes) expire(now time.Time) {
	n.Lock()
	defer n.Unlock()
	n.expireLocked(now)
}

func (n *nodes) expireLocked(now time.Time) {
	for _, v := range n.members {
		n.expireMemberLocked(v, now)
	}
}

func (n *nodes) expireMemberLocked(v member, now time.Time) {
	age := now.Sub(v.Seen)
	if age < n.stale || v.Status == "offline" {
		return
	}
	if v.Online {
		n.state.ExpireNode(v.ID)
		v.Online = false
		v.Status = "expired"
	}
	if age >= n.offline {
		v.Status = "offline"
	}
	n.members[v.ID] = v
}

// Keep the last public inventory visible after routing has been withdrawn.
func (n *nodes) observe() (scheduler.Observation, []discovery.Device) {
	n.Lock()
	defer n.Unlock()
	n.expireLocked(n.now())
	devices := make([]discovery.Device, 0, len(n.members))
	for id, v := range n.members {
		devices = append(devices, discovery.Device{
			ID: "manager-" + id, Label: id, Kind: v.Kind, Tags: []string{"manager"}, Services: v.services,
			Heartbeat: &discovery.Heartbeat{Seen: v.Seen.UTC(), Status: v.Status, Arch: v.Arch, CPUs: v.CPUs},
		})
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
	return n.state.Observe(), devices
}

func (n *nodes) renew(v member) member {
	v.Seen = n.now()
	v.Online = true
	v.Status = "online"
	n.members[v.ID] = v
	return v
}

var label = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,191}$")
var allowed = regexp.MustCompile("^(health|system|config|dependencies(/install)?|catalog(/([A-Za-z0-9_-]+)(/variants)?)?|tasks(/[a-z0-9]+)?|downloads(/[a-z0-9]+(/(pause|resume|retry))?)?|models(/[a-z0-9]+)?|profiles(/[a-z0-9]+(/validate)?)?|instances(/[a-z0-9]+(/(start|stop|restart|metrics|logs))?)?)$")

func (n *nodes) serve(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() && !n.insecure && r.TLS == nil {
		w.WriteHeader(403)
		return
	}
	auth := func(t string) bool {
		return len(t) >= 24 && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+t)) == 1
	}
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/v1/nodes"), "/")
	id, route, _ := strings.Cut(path, "/")
	n.Lock()
	locked := true
	defer func() {
		if locked {
			n.Unlock()
		}
	}()
	if path == "" && r.Method == "GET" && auth(n.admin) {
		n.expireLocked(n.now())
	} else if v, found := n.members[id]; found {
		n.expireMemberLocked(v, n.now())
	}
	v, ok := n.members[id]
	if r.Method == "POST" && path == "register" {
		if !auth(n.join) {
			w.WriteHeader(401)
			return
		}
		var b struct {
			ID, Token string
			Port      int
			TLS       bool
		}
		if json.NewDecoder(r.Body).Decode(&b) != nil || !label.MatchString(b.ID) || b.ID == "register" || len(b.Token) < 24 || b.Token == n.join || b.Token == n.admin || b.Port < 1024 || b.Port > 65535 || !ip.IsLoopback() && !b.TLS && !n.insecure {
			w.WriteHeader(400)
			return
		}
		old, found := n.members[b.ID]
		if n.revoked[b.ID] || found && old.token != b.Token {
			w.WriteHeader(403)
			return
		}
		scheme := "http://"
		if b.TLS {
			scheme = "https://"
		}
		v = n.renew(member{ID: b.ID, host: host, base: scheme + net.JoinHostPort(host, strconv.Itoa(b.Port)), token: b.Token,
			capabilities: capabilities{Kind: "server"}, services: []discovery.Service{}})
		n.state.RegisterNode(b.ID)
		writeJSON(w, 200, v)
		return
	}
	if r.Method == "POST" && (route == "heartbeat" || route == "sync") {
		if !ok || v.host != host || !auth(v.token) {
			w.WriteHeader(401)
			return
		}
		if route == "heartbeat" {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(400)
				return
			}
			if len(data) > 0 {
				var report capabilities
				if json.Unmarshal(data, &report) != nil || !report.valid() {
					w.WriteHeader(400)
					return
				}
				v.capabilities = report
			}
			writeJSON(w, 200, n.renew(v))
			return
		}
		var items []struct {
			ID, PublicModel string
			Port, Capacity  int
		}
		unavailable := r.URL.Query()["unavailable"]
		for _, name := range unavailable {
			if !label.MatchString(name) {
				w.WriteHeader(400)
				return
			}
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || json.Unmarshal(data, &items) != nil || items == nil || len(items)+len(unavailable) > 256 {
			w.WriteHeader(400)
			return
		}
		rows := []scheduler.Managed{}
		ports := map[int]bool{}
		seen := map[string]bool{}
		for _, x := range items {
			if !label.MatchString(x.ID) || !label.MatchString(x.PublicModel) || x.Port < 1024 || x.Port > 65535 || x.Capacity < 1 || x.Capacity > 128 || ports[x.Port] || seen[x.ID] {
				w.WriteHeader(400)
				return
			}
			ports[x.Port] = true
			seen[x.ID] = true
			rows = append(rows, scheduler.Managed{ID: "manager:" + id + ":" + x.ID, URL: "http://" + net.JoinHostPort(host, strconv.Itoa(x.Port)) + "/v1/chat/completions", Model: x.PublicModel, Capacity: x.Capacity})
		}
		v.services = make([]discovery.Service, 0, len(rows))
		for _, row := range rows {
			v.services = append(v.services, discovery.Service{Instance: row.ID, Models: []string{row.Model}})
		}
		n.renew(v)
		writeJSON(w, 200, map[string]int{"busy": n.state.Reconcile(id, rows, unavailable)})
		return
	}
	if !auth(n.admin) {
		w.WriteHeader(401)
		return
	}
	if path == "" && r.Method == "GET" {
		a := []member{}
		for _, x := range n.members {
			a = append(a, x)
		}
		writeJSON(w, 200, a)
		return
	}
	if !ok {
		w.WriteHeader(404)
		return
	}
	if route == "" {
		switch r.Method {
		case "GET":
			writeJSON(w, 200, v)
		case "DELETE":
			n.revoked[id] = true
			delete(n.members, id)
			n.state.RemoveNode(id)
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
		return
	}
	if !allowed.MatchString(route) {
		w.WriteHeader(404)
		return
	}
	if !v.Online {
		w.WriteHeader(503)
		return
	}
	n.Unlock()
	locked = false
	target := v.base + "/api/v1/" + route
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, e := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if e != nil {
		w.WriteHeader(400)
		return
	}
	req.Header.Set("Authorization", "Bearer "+v.token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		w.WriteHeader(502)
		return
	}
	defer res.Body.Close()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json")
	if route == "tasks/events" && res.StatusCode == 200 {
		w.Header().Set("Content-Type", "text/event-stream")
		buf := make([]byte, 32768)
		for {
			n, e := res.Body.Read(buf)
			if n > 0 {
				if _, err := w.Write(buf[:n]); err != nil {
					return
				}
				http.NewResponseController(w).Flush()
			}
			if e != nil {
				return
			}
		}
	}
	w.WriteHeader(res.StatusCode)
	io.Copy(w, io.LimitReader(res.Body, 16<<20))
}
