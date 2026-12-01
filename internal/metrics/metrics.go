// Package metrics defines the Prometheus metrics every service exposes on /metrics.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	SamplesPublished = promauto.NewCounter(prometheus.CounterOpts{
		Name: "ran_samples_published_total",
		Help: "KPI samples published by the simulator.",
	})
	SamplesIngested = promauto.NewCounter(prometheus.CounterOpts{
		Name: "ran_samples_ingested_total",
		Help: "KPI samples stored by the ingest service.",
	})
	IngestBatchSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "ran_ingest_batch_seconds",
		Help:    "Time to store and score one batch of samples.",
		Buckets: prometheus.ExponentialBuckets(0.001, 2, 14),
	})
	AnomalyEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ran_anomaly_events_total",
		Help: "Anomaly events by kind (opened, escalated, cleared), KPI and severity.",
	}, []string{"event", "kpi", "severity"})
	OpenAnomalies = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "ran_open_anomalies",
		Help: "Anomalies currently open, by severity.",
	}, []string{"severity"})
	AssistantRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ran_assistant_requests_total",
		Help: "Assistant questions by outcome (ok, offline, error).",
	}, []string{"outcome"})
	AssistantToolCalls = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ran_assistant_tool_calls_total",
		Help: "Tool calls made by the LLM assistant.",
	}, []string{"tool"})
	AssistantSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "ran_assistant_seconds",
		Help:    "Time to answer one assistant question.",
		Buckets: prometheus.ExponentialBuckets(0.25, 2, 10),
	})
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ran_http_requests_total",
		Help: "HTTP requests by route and status code.",
	}, []string{"route", "code"})
	httpSeconds = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "ran_http_request_seconds",
		Help:    "HTTP request latency by route.",
		Buckets: prometheus.DefBuckets,
	}, []string{"route"})
)

// Handler serves the Prometheus scrape endpoint.
func Handler() http.Handler { return promhttp.Handler() }

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

// Instrument records request count and latency, labelled by the matched route pattern
// (not the raw path, which would explode label cardinality).
func Instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		httpRequests.WithLabelValues(route, strconv.Itoa(rec.code)).Inc()
		httpSeconds.WithLabelValues(route).Observe(time.Since(start).Seconds())
	})
}
