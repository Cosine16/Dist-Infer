package scheduler

import (
	_ "embed"
	"html/template"
	"net/http"
	"sort"
	"time"

	"github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"
)

var (
	//go:embed monitor.html
	monitorPage string
	//go:embed monitor.mjs
	monitorScript string

	monitorPageTemplate = template.Must(template.New("monitor").Parse(monitorPage))
)

type monitorHandler struct {
	instanceID      string
	refreshInterval time.Duration
	modelIDs        []string
	health          *HealthChecker
}

// monitorStatus reports scheduler process observation plus sparse per-instance
// backend availability. Alive means this status API responded. Ready means
// configuration loaded and the HTTP service accepts requests; neither asserts
// inference-backend health. ObservedAt is a UTC wall-clock display value;
// browsers use their own receipt time for freshness. RefreshIntervalMS comes
// from static configuration and changes only after a restart.
type monitorStatus struct {
	InstanceID        string                   `json:"instance_id"`
	Alive             bool                     `json:"alive"`
	Ready             bool                     `json:"ready"`
	ObservedAt        time.Time                `json:"observed_at"`
	RefreshIntervalMS int64                    `json:"refresh_interval_ms"`
	Configuration     monitorConfiguration     `json:"configuration"`
	BackendInstances  []monitorBackendInstance `json:"backend_instances"`
}

// monitorBackendInstance is the sparse public view of one configured
// inference instance: its safe label and current health-gate availability.
// Endpoint URLs and health paths must never enter this snapshot.
type monitorBackendInstance struct {
	InstanceID string `json:"instance_id"`
	Available  bool   `json:"available"`
}

// monitorConfiguration deliberately contains only public model IDs and their count;
// backend URLs, backend model names, and local paths must not enter this snapshot.
type monitorConfiguration struct {
	ModelCount int      `json:"model_count"`
	ModelIDs   []string `json:"model_ids"`
}

func newMonitorHandler(cfg config.Config, health *HealthChecker) monitorHandler {
	modelIDs := make([]string, 0, len(cfg.Models))
	for _, model := range cfg.Models {
		modelIDs = append(modelIDs, model.ID)
	}
	sort.Strings(modelIDs)
	return monitorHandler{
		instanceID:      cfg.Monitor.InstanceID,
		refreshInterval: cfg.Monitor.RefreshInterval.Duration,
		modelIDs:        modelIDs,
		health:          health,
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

func (h monitorHandler) serveScript(w http.ResponseWriter, r *http.Request) {
	if !allowMonitorRead(w, r) {
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(monitorScript))
}

func (h monitorHandler) serveStatus(w http.ResponseWriter, r *http.Request) {
	if !allowMonitorRead(w, r) {
		return
	}
	// Instances report in configured order; availability is read live so the
	// snapshot reflects the health gate at observation time.
	instances := make([]monitorBackendInstance, 0, len(h.health.instances))
	for _, instance := range h.health.instances {
		instances = append(instances, monitorBackendInstance{
			InstanceID: instance.id,
			Available:  h.health.available(instance.id),
		})
	}
	writeJSON(w, http.StatusOK, monitorStatus{
		InstanceID:        h.instanceID,
		Alive:             true,
		Ready:             true,
		ObservedAt:        time.Now().UTC(),
		RefreshIntervalMS: h.refreshInterval.Milliseconds(),
		Configuration: monitorConfiguration{
			ModelCount: len(h.modelIDs),
			ModelIDs:   h.modelIDs,
		},
		BackendInstances: instances,
	})
}
