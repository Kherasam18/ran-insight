// Package model holds the domain types shared by every RAN Insight service.
package model

import (
	"fmt"
	"strings"
	"time"
)

// KPI identifies one of the cell-level key performance indicators we track.
type KPI string

const (
	PRBUtil      KPI = "prb_util"      // downlink PRB utilisation, %
	RRCSuccess   KPI = "rrc_success"   // RRC setup success rate, %
	DropRate     KPI = "drop_rate"     // call (bearer) drop rate, %
	DLThroughput KPI = "dl_throughput" // average downlink user throughput, Mbps
)

// AllKPIs lists every KPI in display order.
var AllKPIs = []KPI{PRBUtil, RRCSuccess, DropRate, DLThroughput}

// KPIInfo describes how a KPI is displayed and judged.
type KPIInfo struct {
	Label          string  `json:"label"`
	Unit           string  `json:"unit"`
	HigherIsBetter bool    `json:"higher_is_better"`
	MinStdDev      float64 `json:"-"` // floor for the detector's standard deviation
}

var kpiInfo = map[KPI]KPIInfo{
	PRBUtil:      {Label: "PRB utilisation (DL)", Unit: "%", HigherIsBetter: false, MinStdDev: 3},
	RRCSuccess:   {Label: "RRC setup success rate", Unit: "%", HigherIsBetter: true, MinStdDev: 0.3},
	DropRate:     {Label: "Call drop rate", Unit: "%", HigherIsBetter: false, MinStdDev: 0.1},
	DLThroughput: {Label: "DL user throughput", Unit: "Mbps", HigherIsBetter: true, MinStdDev: 5},
}

// Info returns display and scoring metadata for the KPI.
func (k KPI) Info() KPIInfo { return kpiInfo[k] }

// Valid reports whether k is a known KPI.
func (k KPI) Valid() bool {
	_, ok := kpiInfo[k]
	return ok
}

// ParseKPI converts a string such as "drop_rate" into a KPI.
func ParseKPI(s string) (KPI, error) {
	k := KPI(strings.ToLower(strings.TrimSpace(s)))
	if !k.Valid() {
		return "", fmt.Errorf("unknown KPI %q (want one of prb_util, rrc_success, drop_rate, dl_throughput)", s)
	}
	return k, nil
}

// Sample is one measurement period for one cell.
type Sample struct {
	CellID       int       `json:"cell_id"`
	Time         time.Time `json:"ts"`
	PRBUtil      float64   `json:"prb_util"`
	RRCSuccess   float64   `json:"rrc_success"`
	DropRate     float64   `json:"drop_rate"`
	DLThroughput float64   `json:"dl_throughput"`
}

// Value returns the sample's value for k.
func (s Sample) Value(k KPI) float64 {
	switch k {
	case PRBUtil:
		return s.PRBUtil
	case RRCSuccess:
		return s.RRCSuccess
	case DropRate:
		return s.DropRate
	case DLThroughput:
		return s.DLThroughput
	}
	return 0
}

// Cells are grouped three to a site (sectors 1-3), so cell 214 is site 72, sector 1.

// CellName returns the display name for a cell, e.g. CELL-214.
func CellName(id int) string { return fmt.Sprintf("CELL-%03d", id) }

// SiteOf returns the site a cell belongs to.
func SiteOf(cellID int) int { return (cellID-1)/3 + 1 }

// SectorOf returns the cell's sector (1-3) on its site.
func SectorOf(cellID int) int { return (cellID-1)%3 + 1 }

// SiteName returns the display name for a site, e.g. SITE-072.
func SiteName(site int) string { return fmt.Sprintf("SITE-%03d", site) }

// SiteCells returns the IDs of every cell on the site, limited to maxCell.
func SiteCells(site, maxCell int) []int {
	var ids []int
	for i := 1; i <= 3; i++ {
		id := (site-1)*3 + i
		if id <= maxCell {
			ids = append(ids, id)
		}
	}
	return ids
}

// Severity grades how far a KPI has moved from its baseline.
type Severity string

const (
	SeverityMinor    Severity = "minor"
	SeverityMajor    Severity = "major"
	SeverityCritical Severity = "critical"
)

// Rank orders severities: critical > major > minor > none.
func (s Severity) Rank() int {
	switch s {
	case SeverityMinor:
		return 1
	case SeverityMajor:
		return 2
	case SeverityCritical:
		return 3
	}
	return 0
}

// SeverityForScore maps a deviation score (standard deviations in the bad direction) to a severity.
func SeverityForScore(score float64) Severity {
	switch {
	case score >= 8:
		return SeverityCritical
	case score >= 5:
		return SeverityMajor
	default:
		return SeverityMinor
	}
}

// AnomalyStatus says whether an anomaly is still active.
type AnomalyStatus string

const (
	StatusOpen    AnomalyStatus = "open"
	StatusCleared AnomalyStatus = "cleared"
)

// Anomaly is a period where one KPI on one cell stayed well outside its baseline.
type Anomaly struct {
	ID        string        `json:"id"`
	CellID    int           `json:"cell_id"`
	CellName  string        `json:"cell_name"`
	KPI       KPI           `json:"kpi"`
	Severity  Severity      `json:"severity"`
	Status    AnomalyStatus `json:"status"`
	StartedAt time.Time     `json:"started_at"`
	LastSeen  time.Time     `json:"last_seen"`
	ClearedAt *time.Time    `json:"cleared_at,omitempty"`
	Baseline  float64       `json:"baseline"` // expected value when the anomaly opened
	Worst     float64       `json:"worst"`    // worst value seen while open
	Score     float64       `json:"score"`    // peak deviation in standard deviations (positive = worse)
}

// Chunk is one retrievable piece of the knowledge base.
type Chunk struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	Embedding []float32 `json:"-"`
}

// ScoredChunk is a search hit with its cosine similarity to the query.
type ScoredChunk struct {
	Chunk
	Score float64 `json:"score"`
}
