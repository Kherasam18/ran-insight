package detect

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/kherasam18/ran-insight/internal/model"
)

func sampleAt(i int, drop float64) model.Sample {
	return model.Sample{
		CellID:       7,
		Time:         time.Unix(1_700_000_000+int64(i), 0),
		PRBUtil:      50,
		RRCSuccess:   99.5,
		DropRate:     drop,
		DLThroughput: 120,
	}
}

func TestOpensEscalatesAndClears(t *testing.T) {
	d := New(DefaultConfig())
	rng := rand.New(rand.NewPCG(1, 2))
	i := 0
	feed := func(n int, drop func() float64) []Event {
		var evs []Event
		for range n {
			evs = append(evs, d.Observe(sampleAt(i, drop()))...)
			i++
		}
		return evs
	}

	// Healthy: drop rate around 0.3% with small noise. Nothing should fire.
	if evs := feed(200, func() float64 { return 0.3 + 0.03*rng.NormFloat64() }); len(evs) != 0 {
		t.Fatalf("healthy series produced events: %+v", evs)
	}

	// Drop rate rises to 0.75% (about 4.5 std devs, minor), then climbs to 2.5% (critical).
	evs := feed(10, func() float64 { return 0.75 })
	if len(evs) == 0 || evs[0].Kind != Opened || evs[0].Anomaly.KPI != model.DropRate {
		t.Fatalf("expected an opened drop_rate anomaly, got %+v", evs)
	}
	if evs[0].Anomaly.Baseline < 0.25 || evs[0].Anomaly.Baseline > 0.35 {
		t.Errorf("baseline %.2f should be near 0.3", evs[0].Anomaly.Baseline)
	}
	before := evs[0].Anomaly.Severity
	evs = feed(5, func() float64 { return 2.5 })
	if len(evs) == 0 || evs[0].Kind != Escalated || evs[0].Anomaly.Severity.Rank() <= before.Rank() {
		t.Fatalf("expected escalation from %s, got %+v", before, evs)
	}
	// Already critical: a further fall is reported as Worsened with the new worst value.
	evs = feed(3, func() float64 { return 4.0 })
	if len(evs) != 1 || evs[0].Kind != Worsened || evs[0].Anomaly.Worst != 4.0 {
		t.Fatalf("expected one worsened event at 4.0, got %+v", evs)
	}
	if open := d.OpenCount(); len(open) != 1 {
		t.Fatalf("expected exactly one open anomaly, got %v", open)
	}

	// Baseline must stay frozen during the fault.
	if b, _ := d.Baseline(7, model.DropRate); b > 0.4 {
		t.Errorf("baseline drifted to %.2f during the anomaly", b)
	}

	// Recovery clears it.
	evs = feed(10, func() float64 { return 0.3 })
	if len(evs) != 1 || evs[0].Kind != Cleared || evs[0].Anomaly.ClearedAt == nil {
		t.Fatalf("expected one cleared event, got %+v", evs)
	}
}

func TestIgnoresShortSpikes(t *testing.T) {
	d := New(DefaultConfig())
	for i := range 100 {
		d.Observe(sampleAt(i, 0.3))
	}
	// Two bad samples are fewer than OpenAfter (3): no anomaly.
	for i := 100; i < 102; i++ {
		if evs := d.Observe(sampleAt(i, 3)); len(evs) != 0 {
			t.Fatalf("spike opened an anomaly: %+v", evs)
		}
	}
	if evs := d.Observe(sampleAt(102, 0.3)); len(evs) != 0 {
		t.Fatalf("unexpected events: %+v", evs)
	}
}

func TestDirectionMatters(t *testing.T) {
	d := New(DefaultConfig())
	for i := range 100 {
		d.Observe(sampleAt(i, 0.3))
	}
	// A big throughput increase is good news, not an anomaly.
	for i := 100; i < 110; i++ {
		s := sampleAt(i, 0.3)
		s.DLThroughput = 300
		if evs := d.Observe(s); len(evs) != 0 {
			t.Fatalf("throughput improvement flagged: %+v", evs)
		}
	}
}
