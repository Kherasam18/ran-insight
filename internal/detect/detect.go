// Package detect flags cells whose KPIs move away from their own recent baseline.
//
// Each (cell, KPI) series keeps an exponentially weighted moving average and variance.
// A sample's score is how many standard deviations it sits from the baseline, in the
// direction that is bad for that KPI (a rise in drop rate, a fall in throughput, ...).
// An anomaly opens after several bad samples in a row and clears after several good
// ones. While an anomaly is open the baseline is frozen, so the fault does not become
// the new normal.
package detect

import (
	"fmt"
	"math"
	"sync"

	"github.com/kherasam18/ran-insight/internal/model"
)

// Config tunes the detector.
type Config struct {
	Alpha      float64 // EWMA weight of the newest sample
	Warmup     int     // samples needed before scoring starts
	OpenScore  float64 // score that counts as a bad sample
	ClearScore float64 // score below which a sample counts as recovered
	OpenAfter  int     // consecutive bad samples needed to open an anomaly
	ClearAfter int     // consecutive good samples needed to clear it
}

// DefaultConfig works well at one sample per cell per second.
func DefaultConfig() Config {
	return Config{Alpha: 0.05, Warmup: 30, OpenScore: 3, ClearScore: 1.5, OpenAfter: 3, ClearAfter: 5}
}

// EventKind says what happened to an anomaly.
type EventKind string

const (
	Opened    EventKind = "opened"
	Escalated EventKind = "escalated" // severity went up
	Worsened  EventKind = "worsened"  // same severity, but the worst value moved by at least one std dev
	Cleared   EventKind = "cleared"
)

// Event reports a change to an anomaly.
type Event struct {
	Kind    EventKind
	Anomaly model.Anomaly
}

type seriesKey struct {
	cell int
	kpi  model.KPI
}

type series struct {
	n          int
	mean, m2   float64 // Welford accumulators during warm-up; m2 holds the EWMA variance afterwards
	badStreak  int
	goodStreak int
	open       *model.Anomaly
	reported   float64 // score of the open anomaly when it was last reported
}

func (s *series) std(minStd float64) float64 {
	return math.Max(math.Sqrt(s.m2), minStd)
}

// Detector is safe for concurrent use.
type Detector struct {
	cfg    Config
	mu     sync.Mutex
	series map[seriesKey]*series
}

// New returns a Detector.
func New(cfg Config) *Detector {
	return &Detector{cfg: cfg, series: make(map[seriesKey]*series)}
}

// Observe scores one sample against each KPI's baseline and returns any anomaly changes.
func (d *Detector) Observe(s model.Sample) []Event {
	d.mu.Lock()
	defer d.mu.Unlock()

	var events []Event
	for _, k := range model.AllKPIs {
		key := seriesKey{s.CellID, k}
		st, ok := d.series[key]
		if !ok {
			st = &series{}
			d.series[key] = st
		}
		if ev, ok := d.observe(st, s, k); ok {
			events = append(events, ev)
		}
	}
	return events
}

func (d *Detector) observe(st *series, s model.Sample, k model.KPI) (Event, bool) {
	x := s.Value(k)
	info := k.Info()

	// Warm-up: plain running mean and variance (Welford).
	if st.n < d.cfg.Warmup {
		st.n++
		delta := x - st.mean
		st.mean += delta / float64(st.n)
		st.m2 += delta * (x - st.mean)
		if st.n == d.cfg.Warmup {
			st.m2 /= float64(st.n - 1) // switch m2 from sum of squares to variance
		}
		return Event{}, false
	}

	score := (x - st.mean) / st.std(info.MinStdDev)
	if info.HigherIsBetter {
		score = -score
	}

	if st.open == nil {
		if score >= d.cfg.OpenScore {
			st.badStreak++
		} else {
			st.badStreak = 0
			d.updateBaseline(st, x)
		}
		if st.badStreak < d.cfg.OpenAfter {
			return Event{}, false
		}
		a := model.Anomaly{
			ID:        fmt.Sprintf("%d-%03d-%s", s.Time.UnixMilli(), s.CellID, k),
			CellID:    s.CellID,
			CellName:  model.CellName(s.CellID),
			KPI:       k,
			Severity:  model.SeverityForScore(score),
			Status:    model.StatusOpen,
			StartedAt: s.Time,
			LastSeen:  s.Time,
			Baseline:  round2(st.mean),
			Worst:     x,
			Score:     round2(score),
		}
		st.open = &a
		st.goodStreak = 0
		st.reported = a.Score
		return Event{Kind: Opened, Anomaly: a}, true
	}

	// An anomaly is open: track the worst point and wait for recovery. The baseline stays frozen.
	a := st.open
	a.LastSeen = s.Time
	escalated := false
	if score > a.Score {
		a.Score = round2(score)
		a.Worst = x
		if sev := model.SeverityForScore(score); sev.Rank() > a.Severity.Rank() {
			a.Severity = sev
			escalated = true
		}
	}

	if score < d.cfg.ClearScore {
		st.goodStreak++
	} else {
		st.goodStreak = 0
	}
	if st.goodStreak >= d.cfg.ClearAfter {
		cleared := *a
		t := s.Time
		cleared.Status = model.StatusCleared
		cleared.ClearedAt = &t
		st.open = nil
		st.badStreak = 0
		st.goodStreak = 0
		d.updateBaseline(st, x)
		return Event{Kind: Cleared, Anomaly: cleared}, true
	}
	// Report escalations, and worsening of at least one std dev, so stored anomalies stay current
	// without writing on every sample.
	switch {
	case escalated:
		st.reported = a.Score
		return Event{Kind: Escalated, Anomaly: *a}, true
	case a.Score >= st.reported+1:
		st.reported = a.Score
		return Event{Kind: Worsened, Anomaly: *a}, true
	}
	return Event{}, false
}

// updateBaseline applies the EWMA update to mean and variance.
func (d *Detector) updateBaseline(st *series, x float64) {
	diff := x - st.mean
	incr := d.cfg.Alpha * diff
	st.mean += incr
	st.m2 = (1 - d.cfg.Alpha) * (st.m2 + diff*incr)
}

// Baseline returns the current expected value for a cell's KPI, if warmed up.
func (d *Detector) Baseline(cellID int, k model.KPI) (float64, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.series[seriesKey{cellID, k}]
	if !ok || st.n < d.cfg.Warmup {
		return 0, false
	}
	return st.mean, true
}

// OpenCount returns the number of open anomalies by severity.
func (d *Detector) OpenCount() map[model.Severity]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[model.Severity]int{}
	for _, st := range d.series {
		if st.open != nil {
			out[st.open.Severity]++
		}
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
