package sim

import (
	"testing"
	"time"

	"github.com/kherasam18/ran-insight/internal/detect"
)

// TestDetectorAccuracy runs the full 500-cell network with random faults and scores the detector
// against the simulator's ground truth:
//
//   - precision: share of opened anomalies that were on a cell with an active fault
//     (or one that ended in the last 10 ticks, since the KPIs take a moment to recover)
//   - recall: share of faults that produced at least one anomaly on their cell
//
// Run with -v to see the numbers. Skipped with -short.
func TestDetectorAccuracy(t *testing.T) {
	if testing.Short() {
		t.Skip("long-running evaluation")
	}
	cfg := DefaultConfig()
	cfg.Seed = 7
	s := New(cfg)
	d := detect.New(detect.DefaultConfig())

	type faultKey struct {
		cell  int
		start int
	}
	const ticks = 2000
	const grace = 10
	lastFaultTick := map[int]int{}      // cell -> last tick it had an active fault
	faultStart := map[int]int{}         // cell -> start tick of its current fault
	detected := map[faultKey]bool{}     // fault -> detected?
	faultsByKind := map[FaultKind]int{} // count of faults by kind
	missedByKind := map[FaultKind]int{} // undetected faults by kind
	kindOf := map[faultKey]FaultKind{}
	opened, truePos := 0, 0

	now := time.Unix(1_800_000_000, 0)
	for tick := range ticks {
		for _, f := range s.ActiveFaults() {
			if _, ok := faultStart[f.CellID]; !ok || lastFaultTick[f.CellID] != tick-1 {
				faultStart[f.CellID] = tick
				k := faultKey{f.CellID, tick}
				detected[k] = false
				kindOf[k] = f.Kind
				faultsByKind[f.Kind]++
			}
			lastFaultTick[f.CellID] = tick
		}
		for _, x := range s.Tick(now) {
			for _, ev := range d.Observe(x) {
				if ev.Kind != detect.Opened {
					continue
				}
				opened++
				last, had := lastFaultTick[x.CellID]
				if had && tick-last <= grace {
					truePos++
					detected[faultKey{x.CellID, faultStart[x.CellID]}] = true
				}
			}
		}
		now = now.Add(time.Second)
	}

	// Faults that began during the detector's warm-up cannot be scored fairly, so skip them.
	for k, ok := range detected {
		if !ok && k.start > 40 {
			missedByKind[kindOf[k]]++
		}
	}
	total := 0
	for k := range detected {
		if k.start > 40 {
			total++
		}
	}
	missed := 0
	for _, n := range missedByKind {
		missed += n
	}
	precision := float64(truePos) / float64(max(opened, 1))
	recall := float64(total-missed) / float64(max(total, 1))
	t.Logf("faults: %d (%v); anomalies opened: %d", total, faultsByKind, opened)
	t.Logf("precision %.3f, recall %.3f, missed by kind %v", precision, recall, missedByKind)

	if precision < 0.9 {
		t.Errorf("precision %.3f is below 0.9", precision)
	}
	if recall < 0.9 {
		t.Errorf("recall %.3f is below 0.9", recall)
	}
}
