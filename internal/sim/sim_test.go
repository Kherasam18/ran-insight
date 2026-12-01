package sim

import (
	"testing"
	"time"

	"github.com/kherasam18/ran-insight/internal/detect"
	"github.com/kherasam18/ran-insight/internal/model"
)

func quietConfig() Config {
	cfg := DefaultConfig()
	cfg.Cells = 30
	cfg.Seed = 42
	cfg.FaultRate = 0
	return cfg
}

func TestSamplesStayInRange(t *testing.T) {
	s := New(quietConfig())
	now := time.Now()
	for range 300 {
		for _, x := range s.Tick(now) {
			if x.PRBUtil < 0 || x.PRBUtil > 100 || x.RRCSuccess < 0 || x.RRCSuccess > 100 ||
				x.DropRate < 0 || x.DLThroughput <= 0 {
				t.Fatalf("sample out of range: %+v", x)
			}
		}
	}
}

func TestHardwareFaultHitsWholeSite(t *testing.T) {
	s := New(quietConfig())
	if err := s.InjectFault(14, Hardware, 50); err != nil {
		t.Fatal(err)
	}
	got := map[int]bool{}
	for _, f := range s.ActiveFaults() {
		got[f.CellID] = true
	}
	// Cell 14 is on site 5 with cells 13 and 15.
	for _, id := range []int{13, 14, 15} {
		if !got[id] {
			t.Errorf("cell %d should be faulted, active faults: %+v", id, s.ActiveFaults())
		}
	}
	if err := s.InjectFault(999, Congestion, 10); err == nil {
		t.Error("expected an error for a cell that does not exist")
	}
}

// End to end: the detector should flag an injected interference fault on the right cell and KPIs,
// and nothing on healthy cells.
func TestDetectorFindsInjectedFault(t *testing.T) {
	s := New(quietConfig())
	d := detect.New(detect.DefaultConfig())
	now := time.Now()

	for range 120 {
		for _, x := range s.Tick(now) {
			if evs := d.Observe(x); len(evs) > 0 {
				t.Fatalf("false positive before any fault: %+v", evs)
			}
		}
		now = now.Add(time.Second)
	}

	if err := s.InjectFault(7, Interference, 60); err != nil {
		t.Fatal(err)
	}
	flagged := map[model.KPI]bool{}
	for range 40 {
		for _, x := range s.Tick(now) {
			for _, ev := range d.Observe(x) {
				if ev.Kind != detect.Opened {
					continue
				}
				if ev.Anomaly.CellID != 7 {
					t.Errorf("unexpected anomaly on cell %d: %+v", ev.Anomaly.CellID, ev.Anomaly)
				}
				flagged[ev.Anomaly.KPI] = true
			}
		}
		now = now.Add(time.Second)
	}
	if !flagged[model.DropRate] || !flagged[model.RRCSuccess] {
		t.Fatalf("interference should flag drop_rate and rrc_success, got %v", flagged)
	}
}
