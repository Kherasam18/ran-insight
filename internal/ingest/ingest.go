// Package ingest stores incoming KPI samples and runs anomaly detection on them.
package ingest

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/kherasam18/ran-insight/internal/detect"
	"github.com/kherasam18/ran-insight/internal/metrics"
	"github.com/kherasam18/ran-insight/internal/model"
	"github.com/kherasam18/ran-insight/internal/store"
)

// Pipeline is the bus.Handler used by the ingest service.
//
// Detector state lives in memory. Samples are keyed by cell in Kafka, so with several ingest
// replicas each cell is always scored by the same replica. After a restart the detector
// re-learns each baseline during its warm-up window.
type Pipeline struct {
	Store    store.Store
	Detector *detect.Detector
	Log      *slog.Logger
}

// Handle stores the batch, then scores every sample in time order.
func (p *Pipeline) Handle(ctx context.Context, batch []model.Sample) error {
	start := time.Now()
	sort.SliceStable(batch, func(i, j int) bool { return batch[i].Time.Before(batch[j].Time) })

	if err := p.Store.SaveSamples(ctx, batch); err != nil {
		return err
	}
	for _, s := range batch {
		for _, ev := range p.Detector.Observe(s) {
			if err := p.Store.UpsertAnomaly(ctx, ev.Anomaly); err != nil {
				return err
			}
			metrics.AnomalyEvents.WithLabelValues(string(ev.Kind), string(ev.Anomaly.KPI), string(ev.Anomaly.Severity)).Inc()
			if ev.Kind == detect.Opened || ev.Anomaly.Severity == model.SeverityCritical {
				p.Log.Info("anomaly "+string(ev.Kind), "cell", ev.Anomaly.CellName, "kpi", ev.Anomaly.KPI,
					"severity", ev.Anomaly.Severity, "baseline", ev.Anomaly.Baseline, "value", ev.Anomaly.Worst)
			}
		}
	}

	open := p.Detector.OpenCount()
	for _, sev := range []model.Severity{model.SeverityMinor, model.SeverityMajor, model.SeverityCritical} {
		metrics.OpenAnomalies.WithLabelValues(string(sev)).Set(float64(open[sev]))
	}
	metrics.SamplesIngested.Add(float64(len(batch)))
	metrics.IngestBatchSeconds.Observe(time.Since(start).Seconds())
	return nil
}

// PruneLoop deletes samples older than retention every interval until ctx ends.
func PruneLoop(ctx context.Context, st store.Store, retention, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := st.Prune(ctx, time.Now().Add(-retention)); err != nil && ctx.Err() == nil {
				log.Warn("prune failed", "err", err)
			}
		}
	}
}
