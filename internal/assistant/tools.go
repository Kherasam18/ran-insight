package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/kherasam18/ran-insight/internal/insight"
	"github.com/kherasam18/ran-insight/internal/model"
	"github.com/kherasam18/ran-insight/internal/store"
)

// tool is one function the model can call: its definition plus the Go code that runs it.
type tool struct {
	def anthropic.BetaToolParam
	run func(ctx context.Context, input json.RawMessage) (any, error)
}

func schema(props map[string]any, required ...string) anthropic.BetaToolInputSchemaParam {
	return anthropic.BetaToolInputSchemaParam{
		Properties:  props,
		Required:    required,
		ExtraFields: map[string]any{"additionalProperties": false},
	}
}

var kpiEnum = []string{string(model.PRBUtil), string(model.RRCSuccess), string(model.DropRate), string(model.DLThroughput)}

func (a *Assistant) tools() []tool {
	return []tool{
		{
			def: anthropic.BetaToolParam{
				Name: "get_network_summary",
				Description: anthropic.String("Network-wide status right now: number of cells, healthy vs degraded cells, " +
					"open anomalies by severity and KPI, network averages per KPI, and the most degraded cells. " +
					"Start here for broad questions about network health."),
				InputSchema: schema(map[string]any{}),
			},
			run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return a.insight.Summary(ctx)
			},
		},
		{
			def: anthropic.BetaToolParam{
				Name: "get_cell",
				Description: anthropic.String("Details for one cell: latest KPIs, statistics over its recent samples " +
					"(first, last, min, mean, max per KPI), its open and recent anomalies with baselines, and the status " +
					"of the other sectors on the same site. Use this to diagnose a specific cell; checking the site's " +
					"other sectors tells a site-level fault apart from a single-cell problem."),
				InputSchema: schema(map[string]any{
					"cell_id":         map[string]any{"type": "integer", "description": "Cell number, e.g. 214 for CELL-214."},
					"history_samples": map[string]any{"type": "integer", "description": "How many recent samples to summarise (10-600). Default 60."},
				}, "cell_id"),
			},
			run: a.getCell,
		},
		{
			def: anthropic.BetaToolParam{
				Name:        "list_anomalies",
				Description: anthropic.String("List detected anomalies, newest first. Filter by status and optionally by cell."),
				InputSchema: schema(map[string]any{
					"status":  map[string]any{"type": "string", "enum": []string{"open", "cleared", "all"}, "description": "Default open."},
					"cell_id": map[string]any{"type": "integer", "description": "Only this cell. Omit for all cells."},
					"limit":   map[string]any{"type": "integer", "description": "Maximum results (1-100). Default 25."},
				}),
			},
			run: a.listAnomalies,
		},
		{
			def: anthropic.BetaToolParam{
				Name: "rank_cells",
				Description: anthropic.String("Rank cells by the latest value of one KPI. worst=true returns the worst " +
					"performers (lowest throughput or RRC success, highest PRB utilisation or drop rate)."),
				InputSchema: schema(map[string]any{
					"kpi":   map[string]any{"type": "string", "enum": kpiEnum},
					"worst": map[string]any{"type": "boolean", "description": "Default true."},
					"limit": map[string]any{"type": "integer", "description": "1-50. Default 10."},
				}, "kpi"),
			},
			run: a.rankCells,
		},
		{
			def: anthropic.BetaToolParam{
				Name: "search_knowledge_base",
				Description: anthropic.String("Search the KPI definitions and troubleshooting runbooks. Use it for " +
					"definitions, healthy ranges, likely causes and recommended actions when the provided documents " +
					"do not already cover the question."),
				InputSchema: schema(map[string]any{
					"query": map[string]any{"type": "string", "description": "What to look up, in plain words."},
				}, "query"),
			},
			run: a.searchKB,
		},
	}
}

type kpiStats struct {
	First float64 `json:"first"`
	Last  float64 `json:"last"`
	Min   float64 `json:"min"`
	Mean  float64 `json:"mean"`
	Max   float64 `json:"max"`
}

func (a *Assistant) getCell(ctx context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		CellID         int `json:"cell_id"`
		HistorySamples int `json:"history_samples"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("invalid input: %w", err)
	}
	if in.HistorySamples <= 0 {
		in.HistorySamples = 60
	}
	in.HistorySamples = min(max(in.HistorySamples, 10), 600)

	d, err := a.insight.Cell(ctx, in.CellID, in.HistorySamples)
	if errors.Is(err, insight.ErrNotFound) {
		return nil, fmt.Errorf("cell %d does not exist or has no data yet", in.CellID)
	}
	if err != nil {
		return nil, err
	}

	stats := map[model.KPI]kpiStats{}
	for _, k := range model.AllKPIs {
		if len(d.History) == 0 {
			break
		}
		st := kpiStats{First: d.History[0].Value(k), Last: d.History[len(d.History)-1].Value(k), Min: math.Inf(1), Max: math.Inf(-1)}
		for _, s := range d.History {
			v := s.Value(k)
			st.Min, st.Max = math.Min(st.Min, v), math.Max(st.Max, v)
			st.Mean += v
		}
		st.Mean = math.Round(st.Mean/float64(len(d.History))*100) / 100
		stats[k] = st
	}
	return map[string]any{
		"cell":               d.Cell,
		"samples_summarised": len(d.History),
		"kpi_stats":          stats,
		"anomalies":          d.Anomalies,
		"other_site_cells":   d.SiteCells,
	}, nil
}

func (a *Assistant) listAnomalies(ctx context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		Status string `json:"status"`
		CellID int    `json:"cell_id"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("invalid input: %w", err)
	}
	f := store.AnomalyFilter{CellID: in.CellID, Limit: 25}
	if in.Limit > 0 {
		f.Limit = min(in.Limit, 100)
	}
	switch in.Status {
	case "", "open":
		f.Status = model.StatusOpen
	case "cleared":
		f.Status = model.StatusCleared
	case "all":
	default:
		return nil, fmt.Errorf("status must be open, cleared or all")
	}
	return a.insight.Anomalies(ctx, f)
}

func (a *Assistant) rankCells(ctx context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		KPI   string `json:"kpi"`
		Worst *bool  `json:"worst"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("invalid input: %w", err)
	}
	k, err := model.ParseKPI(in.KPI)
	if err != nil {
		return nil, err
	}
	worst := in.Worst == nil || *in.Worst
	limit := 10
	if in.Limit > 0 {
		limit = min(in.Limit, 50)
	}
	cells, err := a.insight.Rank(ctx, k, limit, worst)
	if err != nil {
		return nil, err
	}
	type row struct {
		Cell   string    `json:"cell"`
		CellID int       `json:"cell_id"`
		Site   string    `json:"site"`
		Value  float64   `json:"value"`
		Unit   string    `json:"unit"`
		Health string    `json:"health"`
		KPI    model.KPI `json:"kpi"`
	}
	out := make([]row, len(cells))
	for i, c := range cells {
		out[i] = row{c.Name, c.CellID, c.Site, c.Latest.Value(k), k.Info().Unit, c.Health, k}
	}
	return out, nil
}

func (a *Assistant) searchKB(ctx context.Context, raw json.RawMessage) (any, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("invalid input: %w", err)
	}
	if in.Query == "" {
		return nil, errors.New("query is required")
	}
	hits, err := a.index.Search(ctx, in.Query, 4)
	if err != nil {
		return nil, err
	}
	type doc struct {
		Source  string  `json:"source"`
		Title   string  `json:"title"`
		Content string  `json:"content"`
		Score   float64 `json:"score"`
	}
	out := make([]doc, len(hits))
	for i, h := range hits {
		out[i] = doc{h.Source, h.Title, h.Content, math.Round(h.Score*1000) / 1000}
	}
	return out, nil
}
