package transport

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/discovery"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/cluster/scheduler"
	"github.com/Cosine16/Dist-Infer/cluster-ctl/scheduler/internal/config"
)

var (
	//go:embed web/dist/index.html web/dist/assets
	monitorFiles embed.FS

	monitorPageTemplate = template.Must(template.ParseFS(monitorFiles, "web/dist/index.html"))
	monitorDocs         = http.StripPrefix("/docs/", http.FileServer(http.FS(monitorSubFS("web/dist/assets/docs"))))
	monitorAssets       = http.StripPrefix("/assets/", http.FileServer(http.FS(monitorSubFS("web/dist/assets"))))
)

func monitorSubFS(dir string) fs.FS {
	assets, err := fs.Sub(monitorFiles, dir)
	if err != nil {
		panic(err)
	}
	return assets
}

type monitorHandler struct {
	session         string
	registry        *discovery.Registry
	probeInterval   time.Duration
	instanceID      string
	refreshInterval time.Duration
	state           *scheduler.DispatchState
}

// monitorStatus reports scheduler process observation plus per-instance
// backend availability. Alive means this status API responded. Ready means
// configuration loaded, the HTTP service accepts requests, and shutdown drain
// has not begun; neither value asserts inference-backend health. ObservedAt is
// a UTC wall-clock display value; browsers use their own receipt time for
// freshness. RefreshIntervalMS comes from static configuration and changes
// only after a restart.
type monitorStatus struct {
	scheduler.Observation
	Session string `json:"session"`
	discovery.Snapshot
	ProbeIntervalMS int64  `json:"probe_interval_ms"`
	InstanceID      string `json:"instance_id"`
	Alive           bool   `json:"alive"`

	RefreshIntervalMS int64                `json:"refresh_interval_ms"`
	Configuration     monitorConfiguration `json:"configuration"`
}

// monitorConfiguration deliberately contains only public model IDs and their count;
// backend URLs, backend model names, and local paths must not enter this snapshot.
type monitorConfiguration struct {
	ModelCount int      `json:"model_count"`
	ModelIDs   []string `json:"model_ids"`
}

func newMonitorHandler(cfg config.Config, state *scheduler.DispatchState, registry *discovery.Registry) monitorHandler {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		panic(err)
	}
	return monitorHandler{
		session:         hex.EncodeToString(nonce[:]),
		registry:        registry,
		probeInterval:   cfg.HealthCheckInterval.Duration,
		instanceID:      cfg.Monitor.InstanceID,
		refreshInterval: cfg.Monitor.RefreshInterval.Duration,
		state:           state,
	}
}

func allowMonitorRead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method must be GET")
		return false
	}
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "invalid_request_error", "query parameters are not supported")
		return false
	}
	return true
}

func (h monitorHandler) servePage(w http.ResponseWriter, r *http.Request) {
	if !allowMonitorRead(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_ = monitorPageTemplate.Execute(w, h.refreshInterval.Milliseconds())
}

func (h monitorHandler) serveAsset(w http.ResponseWriter, r *http.Request) {
	if !allowMonitorRead(w, r) {
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	monitorAssets.ServeHTTP(w, r)
}

func (h monitorHandler) serveStatus(w http.ResponseWriter, r *http.Request) {
	if !allowMonitorRead(w, r) {
		return
	}
	// Health and readiness come from one dispatch-state observation, so the
	// snapshot is coherent: instances report in configured order and readiness
	// flips to false once shutdown drain begins.
	w.Header().Set("Cache-Control", "no-store")
	view := h.state.Observe()
	snap := h.registry.Snapshot()
	ids := make([]string, 0, len(view.Waiting))
	for id := range view.Waiting {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for id, rows := range view.Managed {
		d := discovery.Device{ID: "manager-" + id, Label: id, Kind: "server", Tags: []string{"manager"}, Services: []discovery.Service{}}
		for _, row := range rows {
			d.Services = append(d.Services, discovery.Service{Instance: row.ID, Models: []string{row.Model}})
		}
		snap.Devices = append(snap.Devices, d)
	}
	writeJSON(w, http.StatusOK, monitorStatus{
		Session:         h.session,
		Snapshot:        snap,
		Observation:     view,
		ProbeIntervalMS: h.probeInterval.Milliseconds(),
		InstanceID:      h.instanceID,
		Alive:           true,

		RefreshIntervalMS: h.refreshInterval.Milliseconds(),
		Configuration: monitorConfiguration{
			ModelCount: len(ids),
			ModelIDs:   ids,
		},
	})
}

const requestsPath = "/api/v1/monitor/requests"

func (h monitorHandler) serveRequests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !allowMonitorRead(w, r) {
		return
	}
	if session := r.Header.Get("X-Monitor-Session"); session != "" && session != h.session {
		writeError(w, 409, "stale_session", "scheduler session changed")
		return
	}
	if r.URL.Path == requestsPath {
		writeJSON(w, 200, struct {
			Session  string                   `json:"session"`
			Requests []scheduler.TraceSummary `json:"requests"`
		}{h.session, h.state.RecentRequests()})
		return
	}
	trace, reason := h.state.LookupTrace(strings.TrimPrefix(r.URL.Path, requestsPath+"/"))
	switch reason {
	case "evicted":
		writeError(w, 410, reason, "request trace evicted")
	case "not_found":
		writeError(w, 404, reason, "unknown request")
	default:
		writeJSON(w, 200, struct {
			Session string `json:"session"`
			scheduler.Trace
		}{h.session, trace})
	}
}
