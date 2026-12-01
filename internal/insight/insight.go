// Package insight turns stored samples and anomalies into the views used by the
// dashboard and by the assistant's tools.
package insight

import (
	"context"
	"errors"
	"math"
	"sort"
	"time"

	"github.com/kherasam18/ran-insight/internal/model"
	"github.com/kherasam18/ran-insight/internal/store"
)

// ErrNotFound is returned for a cell with no data.
var ErrNotFound = errors.New("cell not found")

// Service reads from a store. It holds no state of its own, so any number of API replicas can run it.
type Service struct {
	Store store.Store
}

// CellStatus is a cell's newest sample plus its health.
type CellStatus struct {
	CellID       int          `json:"cell_id"`
	Name         string       `json:"name"`
	Site         string       `json:"site"`
	Sector       int          `json:"sector"`
	Latest       model.Sample `json:"latest"`
	Health       string       `json:"health"` // ok, minor, major or critical
	DegradedKPIs []model.KPI  `json:"degraded_kpis"`
}

// Summary is the network-wide view.
type Summary struct {
	Cells         int                   `json:"cells"`
	Healthy       int                   `json:"healthy"`
	Degraded      int                   `json:"degraded"`
	OpenAnomalies map[string]int        `json:"open_anomalies"` // minor, major, critical, total
	OpenByKPI     map[model.KPI]int     `json:"open_by_kpi"`
	Averages      map[model.KPI]float64 `json:"averages"`
	WorstCells    []CellStatus          `json:"worst_cells"`
	UpdatedAt     time.Time             `json:"updated_at"`
}

// CellDetail is everything about one cell.
type CellDetail struct {
	Cell      CellStatus      `json:"cell"`
	History   []model.Sample  `json:"history"`
	Anomalies []model.Anomaly `json:"anomalies"`
	SiteCells []CellStatus    `json:"site_cells"`
}

// Cells returns every cell with its health, ordered by cell ID.
func (s *Service) Cells(ctx context.Context) ([]CellStatus, error) {
	latest, err := s.Store.LatestSamples(ctx)
	if err != nil {
		return nil, err
	}
	open, err := s.Store.ListAnomalies(ctx, store.AnomalyFilter{Status: model.StatusOpen})
	if err != nil {
		return nil, err
	}
	byCell := map[int][]model.Anomaly{}
	for _, a := range open {
		byCell[a.CellID] = append(byCell[a.CellID], a)
	}
	out := make([]CellStatus, len(latest))
	for i, x := range latest {
		out[i] = status(x, byCell[x.CellID])
	}
	return out, nil
}

func status(latest model.Sample, open []model.Anomaly) CellStatus {
	cs := CellStatus{
		CellID:       latest.CellID,
		Name:         model.CellName(latest.CellID),
		Site:         model.SiteName(model.SiteOf(latest.CellID)),
		Sector:       model.SectorOf(latest.CellID),
		Latest:       latest,
		Health:       "ok",
		DegradedKPIs: []model.KPI{},
	}
	worst := 0
	for _, a := range open {
		cs.DegradedKPIs = append(cs.DegradedKPIs, a.KPI)
		if r := a.Severity.Rank(); r > worst {
			worst = r
			cs.Health = string(a.Severity)
		}
	}
	sort.Slice(cs.DegradedKPIs, func(i, j int) bool { return cs.DegradedKPIs[i] < cs.DegradedKPIs[j] })
	return cs
}

func healthRank(h string) int { return model.Severity(h).Rank() }

// Summary aggregates the whole network.
func (s *Service) Summary(ctx context.Context) (Summary, error) {
	cells, err := s.Cells(ctx)
	if err != nil {
		return Summary{}, err
	}
	open, err := s.Store.ListAnomalies(ctx, store.AnomalyFilter{Status: model.StatusOpen})
	if err != nil {
		return Summary{}, err
	}
	sum := Summary{
		Cells:         len(cells),
		OpenAnomalies: map[string]int{"minor": 0, "major": 0, "critical": 0, "total": len(open)},
		OpenByKPI:     map[model.KPI]int{},
		Averages:      map[model.KPI]float64{},
		WorstCells:    []CellStatus{},
	}
	for _, a := range open {
		sum.OpenAnomalies[string(a.Severity)]++
		sum.OpenByKPI[a.KPI]++
	}
	for _, c := range cells {
		if c.Health == "ok" {
			sum.Healthy++
		} else {
			sum.Degraded++
		}
		for _, k := range model.AllKPIs {
			sum.Averages[k] += c.Latest.Value(k)
		}
		if c.Latest.Time.After(sum.UpdatedAt) {
			sum.UpdatedAt = c.Latest.Time
		}
	}
	if len(cells) > 0 {
		for _, k := range model.AllKPIs {
			sum.Averages[k] = math.Round(sum.Averages[k]/float64(len(cells))*100) / 100
		}
	}

	degraded := make([]CellStatus, 0)
	for _, c := range cells {
		if c.Health != "ok" {
			degraded = append(degraded, c)
		}
	}
	sort.SliceStable(degraded, func(i, j int) bool {
		ri, rj := healthRank(degraded[i].Health), healthRank(degraded[j].Health)
		if ri != rj {
			return ri > rj
		}
		return len(degraded[i].DegradedKPIs) > len(degraded[j].DegradedKPIs)
	})
	if len(degraded) > 8 {
		degraded = degraded[:8]
	}
	sum.WorstCells = degraded
	return sum, nil
}

// Cell returns one cell's status, recent history, anomalies and the other cells on its site.
func (s *Service) Cell(ctx context.Context, cellID, historyLimit int) (CellDetail, error) {
	cells, err := s.Cells(ctx)
	if err != nil {
		return CellDetail{}, err
	}
	var d CellDetail
	found := false
	site := model.SiteOf(cellID)
	for _, c := range cells {
		switch {
		case c.CellID == cellID:
			d.Cell, found = c, true
		case model.SiteOf(c.CellID) == site:
			d.SiteCells = append(d.SiteCells, c)
		}
	}
	if !found {
		return CellDetail{}, ErrNotFound
	}
	if d.History, err = s.Store.CellHistory(ctx, cellID, historyLimit); err != nil {
		return CellDetail{}, err
	}
	if d.Anomalies, err = s.Store.ListAnomalies(ctx, store.AnomalyFilter{CellID: cellID, Limit: 20}); err != nil {
		return CellDetail{}, err
	}
	if d.SiteCells == nil {
		d.SiteCells = []CellStatus{}
	}
	if d.Anomalies == nil {
		d.Anomalies = []model.Anomaly{}
	}
	return d, nil
}

// Anomalies lists anomalies matching the filter.
func (s *Service) Anomalies(ctx context.Context, f store.AnomalyFilter) ([]model.Anomaly, error) {
	out, err := s.Store.ListAnomalies(ctx, f)
	if out == nil {
		out = []model.Anomaly{}
	}
	return out, err
}

// Rank returns the limit worst (or best) cells for a KPI, based on the newest samples.
func (s *Service) Rank(ctx context.Context, k model.KPI, limit int, worst bool) ([]CellStatus, error) {
	cells, err := s.Cells(ctx)
	if err != nil {
		return nil, err
	}
	// "Worse" means lower for KPIs where higher is better, and higher otherwise.
	lowFirst := k.Info().HigherIsBetter == worst
	sort.SliceStable(cells, func(i, j int) bool {
		a, b := cells[i].Latest.Value(k), cells[j].Latest.Value(k)
		if lowFirst {
			return a < b
		}
		return a > b
	})
	if limit > 0 && len(cells) > limit {
		cells = cells[:limit]
	}
	return cells, nil
}
