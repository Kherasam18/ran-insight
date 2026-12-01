// Package sim generates realistic-looking cell KPIs for a simulated radio access network,
// including a daily traffic cycle and injected faults.
package sim

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/kherasam18/ran-insight/internal/model"
)

// FaultKind is the type of problem injected into a cell.
type FaultKind string

const (
	// Congestion: more traffic than the cell can carry. PRB utilisation climbs, throughput falls.
	Congestion FaultKind = "congestion"
	// Interference: uplink interference. RRC setups fail and calls drop.
	Interference FaultKind = "interference"
	// Hardware: a radio unit or transport fault that hits every sector on the site.
	Hardware FaultKind = "hardware"
)

// ParseFaultKind converts a string to a FaultKind.
func ParseFaultKind(s string) (FaultKind, error) {
	switch k := FaultKind(strings.ToLower(strings.TrimSpace(s))); k {
	case Congestion, Interference, Hardware:
		return k, nil
	}
	return "", fmt.Errorf("unknown fault kind %q (want congestion, interference or hardware)", s)
}

// Config controls the simulated network.
type Config struct {
	Cells         int           // number of cells (3 per site)
	Seed          uint64        // random seed; same seed gives the same network
	SimStep       time.Duration // simulated time that passes per tick (drives the daily cycle)
	FaultRate     float64       // chance per cell per tick that a random fault starts
	MinFaultTicks int
	MaxFaultTicks int
}

// DefaultConfig returns a 500-cell network where a simulated day lasts 12 minutes at one tick per second.
func DefaultConfig() Config {
	return Config{
		Cells:         500,
		Seed:          uint64(time.Now().UnixNano()),
		SimStep:       2 * time.Minute,
		FaultRate:     0.0004,
		MinFaultTicks: 40,
		MaxFaultTicks: 150,
	}
}

// Fault is an active injected problem on one cell.
type Fault struct {
	CellID   int       `json:"cell_id"`
	Kind     FaultKind `json:"kind"`
	Age      int       `json:"age_ticks"`
	Duration int       `json:"duration_ticks"`
}

type cell struct {
	baseLoad float64 // share of capacity used at the busy hour
	capacity float64 // peak user throughput when the cell is empty, Mbps
	quality  float64 // radio conditions, 1 = perfect
	fault    *Fault
}

// Simulator produces one Sample per cell on every Tick. It is safe for concurrent use.
type Simulator struct {
	mu      sync.Mutex
	cfg     Config
	rng     *rand.Rand
	cells   []cell
	simTime time.Time
}

// New builds a simulator with randomised but stable per-cell characteristics.
func New(cfg Config) *Simulator {
	if cfg.Cells <= 0 {
		cfg.Cells = 500
	}
	if cfg.SimStep <= 0 {
		cfg.SimStep = 2 * time.Minute
	}
	if cfg.MinFaultTicks <= 0 {
		cfg.MinFaultTicks = 40
	}
	if cfg.MaxFaultTicks < cfg.MinFaultTicks {
		cfg.MaxFaultTicks = cfg.MinFaultTicks
	}
	rng := rand.New(rand.NewPCG(cfg.Seed, 0x9e3779b97f4a7c15))
	cells := make([]cell, cfg.Cells)
	for i := range cells {
		cells[i] = cell{
			baseLoad: 0.35 + 0.4*rng.Float64(),
			capacity: 150 + 250*rng.Float64(),
			quality:  0.9 + 0.1*rng.Float64(),
		}
	}
	return &Simulator{
		cfg:     cfg,
		rng:     rng,
		cells:   cells,
		simTime: time.Date(2026, 1, 1, 7, 0, 0, 0, time.UTC),
	}
}

// Cells returns the number of simulated cells.
func (s *Simulator) Cells() int { return s.cfg.Cells }

// Tick advances simulated time by one step and returns a sample for every cell, stamped with now.
func (s *Simulator) Tick(now time.Time) []model.Sample {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.simTime = s.simTime.Add(s.cfg.SimStep)
	diurnal := dailyLoad(s.simTime)
	s.startRandomFaults()

	out := make([]model.Sample, len(s.cells))
	for i := range s.cells {
		out[i] = s.sample(i, diurnal, now)
	}
	return out
}

// dailyLoad returns the traffic level for the time of day: lowest at 04:00, highest at 16:00.
func dailyLoad(t time.Time) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	return 0.25 + 0.75*(0.5-0.5*math.Cos(2*math.Pi*(h-4)/24))
}

func (s *Simulator) sample(i int, diurnal float64, now time.Time) model.Sample {
	c := &s.cells[i]
	n := s.rng.NormFloat64

	load := c.baseLoad * diurnal * (1 + 0.04*n())
	quality := c.quality
	rrc := 99.6 + 0.12*n()
	drop := 0.25 + 0.04*n()

	if f := c.fault; f != nil {
		st := faultStrength(f)
		switch f.Kind {
		case Congestion:
			load += 0.45 * st
		case Interference:
			quality *= 1 - 0.45*st
			rrc -= 5 * st
			drop += 2.2 * st
		case Hardware:
			quality *= 1 - 0.8*st
			rrc -= 12 * st
			drop += 3.5 * st
		}
		f.Age++
		if f.Age >= f.Duration {
			c.fault = nil
		}
	}

	load = clamp(load, 0.01, 1)
	if load > 0.9 { // an overloaded cell starts rejecting and dropping users
		rrc -= (load - 0.9) * 20
		drop += (load - 0.9) * 6
	}
	thr := c.capacity * quality * (1 - 0.75*load*load) * (1 + 0.03*n())

	return model.Sample{
		CellID:       i + 1,
		Time:         now,
		PRBUtil:      round2(clamp(100*load+1.5*n(), 0.5, 100)),
		RRCSuccess:   round2(clamp(rrc, 0, 100)),
		DropRate:     round2(clamp(drop, 0, 100)),
		DLThroughput: round2(math.Max(thr, 0.5)),
	}
}

// faultStrength ramps a fault in over 8 ticks and out over its last 5, so KPIs degrade gradually.
func faultStrength(f *Fault) float64 {
	up := math.Min(1, float64(f.Age+1)/8)
	down := math.Min(1, float64(f.Duration-f.Age)/5)
	return math.Min(up, down)
}

func (s *Simulator) startRandomFaults() {
	if s.cfg.FaultRate <= 0 {
		return
	}
	for i := range s.cells {
		if s.cells[i].fault != nil || s.rng.Float64() >= s.cfg.FaultRate {
			continue
		}
		kind := Congestion
		switch r := s.rng.Float64(); {
		case r < 0.15:
			kind = Hardware
		case r < 0.5:
			kind = Interference
		}
		duration := s.cfg.MinFaultTicks + s.rng.IntN(s.cfg.MaxFaultTicks-s.cfg.MinFaultTicks+1)
		s.applyFault(i+1, kind, duration)
	}
}

// applyFault starts a fault; hardware faults hit every cell on the site. Caller holds s.mu.
func (s *Simulator) applyFault(cellID int, kind FaultKind, duration int) {
	targets := []int{cellID}
	if kind == Hardware {
		targets = model.SiteCells(model.SiteOf(cellID), len(s.cells))
	}
	for _, id := range targets {
		s.cells[id-1].fault = &Fault{CellID: id, Kind: kind, Duration: duration}
	}
}

// InjectFault starts a fault on demand, for demos and tests.
func (s *Simulator) InjectFault(cellID int, kind FaultKind, durationTicks int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cellID < 1 || cellID > len(s.cells) {
		return fmt.Errorf("cell %d does not exist (1-%d)", cellID, len(s.cells))
	}
	if durationTicks <= 0 {
		durationTicks = 90
	}
	s.applyFault(cellID, kind, durationTicks)
	return nil
}

// ActiveFaults returns the faults currently running (the simulation's ground truth).
func (s *Simulator) ActiveFaults() []Fault {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Fault
	for _, c := range s.cells {
		if c.fault != nil {
			out = append(out, *c.fault)
		}
	}
	return out
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func round2(v float64) float64 { return math.Round(v*100) / 100 }
