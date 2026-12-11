package sessions

import "github.com/prometheus/client_golang/prometheus"

// How a session ended, the outcome label on agent_hub_sessions_ended_total.
const (
	outcomeIdle        = "idle"
	outcomeStalled     = "stalled"
	outcomeEvicted     = "evicted"
	outcomeManual      = "manual"
	outcomeCrashed     = "crashed"
	outcomeFailedStart = "failed_start"
)

type metrics struct {
	active            prometheus.Gauge
	started           prometheus.Counter
	ended             *prometheus.CounterVec
	workspacesDeleted prometheus.Counter
}

func newMetrics(reg prometheus.Registerer) *metrics {
	m := &metrics{
		active: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "agent_hub_sessions_active",
			Help: "Live sessions after the last reconcile.",
		}),
		started: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "agent_hub_sessions_started_total",
			Help: "Session pods started.",
		}),
		ended: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_hub_sessions_ended_total",
			Help: "Sessions ended, by outcome: idle, stalled, evicted, manual, crashed, failed_start.",
		}, []string{"outcome"}),
		workspacesDeleted: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "agent_hub_workspaces_deleted_total",
			Help: "Workspace PVCs deleted for inactivity or a missing thread.",
		}),
	}
	reg.MustRegister(m.active, m.started, m.ended, m.workspacesDeleted)
	return m
}
