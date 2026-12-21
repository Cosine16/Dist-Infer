package scheduler

import "time"

const metricsStaleAfter = time.Minute

// InstanceMetrics is a detached snapshot of one instance's execution history.
// Running is derived from current jobs. Succeeded, Failed, and Canceled are
// exclusive outcomes; Timeouts and Unavailable are included in Failed. Average
// and last durations cover every completed execution, including failures and
// cancellation. Their nil values distinguish no sample from a measured zero.
// UpdatedAt is the UTC completion time. Stale marks a sample at least 60
// seconds old; it does not describe instance health.
type InstanceMetrics struct {
	Running     int        `json:"running"`
	Succeeded   uint64     `json:"succeeded"`
	Failed      uint64     `json:"failed"`
	Canceled    uint64     `json:"canceled"`
	Timeouts    uint64     `json:"timeouts"`
	Unavailable uint64     `json:"unavailable"`
	AverageUS   *int64     `json:"average_us,omitempty"`
	LastUS      *int64     `json:"last_us,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
	Stale       bool       `json:"stale"`
}

// instanceMetrics keeps only aggregates and the latest completion timestamp.
type instanceMetrics struct {
	succeeded   uint64
	failed      uint64
	canceled    uint64
	timeouts    uint64
	unavailable uint64
	totalUS     int64
	lastUS      int64
	updatedAt   time.Time
}

func (m *instanceMetrics) record(kind string, execution executionResult) {
	elapsed := execution.elapsed.Microseconds()
	m.totalUS += elapsed
	if !execution.completed.Before(m.updatedAt) {
		m.lastUS = elapsed
		m.updatedAt = execution.completed
	}
	switch kind {
	case "completed":
		m.succeeded++
	case "canceled":
		m.canceled++
	case "backend_timeout":
		m.failed++
		m.timeouts++
	case "backend_unavailable":
		m.failed++
		m.unavailable++
	default:
		m.failed++
	}
}

func (m instanceMetrics) observe(running int, now time.Time) InstanceMetrics {
	view := InstanceMetrics{
		Running:     running,
		Succeeded:   m.succeeded,
		Failed:      m.failed,
		Canceled:    m.canceled,
		Timeouts:    m.timeouts,
		Unavailable: m.unavailable,
		Stale:       !m.updatedAt.IsZero() && now.Sub(m.updatedAt) >= metricsStaleAfter,
	}
	completed := m.succeeded + m.failed + m.canceled
	if completed == 0 {
		return view
	}
	average := m.totalUS / int64(completed)
	last := m.lastUS
	updated := m.updatedAt.UTC()
	view.AverageUS = &average
	view.LastUS = &last
	view.UpdatedAt = &updated
	return view
}
