package observability

import (
	"net/http"
	"strconv"
	"time"

	"dev-agent/internal/jobs"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	registry *prometheus.Registry

	httpRequests  *prometheus.CounterVec
	actionsTotal  *prometheus.CounterVec
	actionLatency *prometheus.HistogramVec
	jobsInflight  prometheus.Gauge
	jobsQueued    prometheus.Gauge
}

func NewMetrics(registry *prometheus.Registry) *Metrics {
	if registry == nil {
		registry = prometheus.NewRegistry()
	}

	m := &Metrics{
		registry: registry,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "dev_agent_http_requests_total",
			Help: "Total HTTP requests processed by dev-agent.",
		}, []string{"path", "method", "status"}),
		actionsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "dev_agent_systemctl_actions_total",
			Help: "Total systemctl actions by action and outcome state.",
		}, []string{"action", "state"}),
		actionLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "dev_agent_systemctl_action_duration_seconds",
			Help:    "Duration of systemctl actions in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"action"}),
		jobsInflight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "dev_agent_jobs_inflight",
			Help: "Number of currently running jobs.",
		}),
		jobsQueued: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "dev_agent_jobs_queued",
			Help: "Number of currently queued jobs.",
		}),
	}

	registry.MustRegister(m.httpRequests, m.actionsTotal, m.actionLatency, m.jobsInflight, m.jobsQueued)
	return m
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *Metrics) ObserveHTTPRequest(path string, method string, status int) {
	if m == nil {
		return
	}
	m.httpRequests.WithLabelValues(path, method, strconv.Itoa(status)).Inc()
}

func (m *Metrics) ObserveAction(action jobs.Action, state jobs.JobState, duration time.Duration) {
	if m == nil {
		return
	}
	m.actionsTotal.WithLabelValues(string(action), string(state)).Inc()
	m.actionLatency.WithLabelValues(string(action)).Observe(duration.Seconds())
}

func (m *Metrics) ObserveQueue(inflight int, queued int) {
	if m == nil {
		return
	}
	m.jobsInflight.Set(float64(inflight))
	m.jobsQueued.Set(float64(queued))
}
