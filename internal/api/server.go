// Package api serves the REST API, the dashboard and the metrics endpoint.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kherasam18/ran-insight/internal/assistant"
	"github.com/kherasam18/ran-insight/internal/insight"
	"github.com/kherasam18/ran-insight/internal/metrics"
	"github.com/kherasam18/ran-insight/internal/model"
	"github.com/kherasam18/ran-insight/internal/sim"
	"github.com/kherasam18/ran-insight/internal/store"
)

// FaultInjector is implemented by the simulator. It is only available when the simulator runs in
// the same process (the "all" command); otherwise the fault endpoints return 404.
type FaultInjector interface {
	InjectFault(cellID int, kind sim.FaultKind, durationTicks int) error
	ActiveFaults() []sim.Fault
}

// Server holds the API's dependencies.
type Server struct {
	Insight   *insight.Service
	Assistant *assistant.Assistant
	Faults    FaultInjector // optional
	Embedder  string        // name of the embedder, shown in the dashboard
	Storage   string        // "memory" or "postgres"
	WebDir    string        // built dashboard; empty to disable
	Log       *slog.Logger
}

// Handler returns the full HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"status": "ready"}) })
	mux.Handle("GET /metrics", metrics.Handler())

	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("GET /api/summary", s.summary)
	mux.HandleFunc("GET /api/cells", s.cells)
	mux.HandleFunc("GET /api/cells/{id}", s.cell)
	mux.HandleFunc("GET /api/anomalies", s.anomalies)
	mux.HandleFunc("POST /api/assistant", s.ask)
	mux.HandleFunc("GET /api/sim/faults", s.listFaults)
	mux.HandleFunc("POST /api/sim/faults", s.injectFault)

	if s.WebDir != "" {
		if _, err := os.Stat(filepath.Join(s.WebDir, "index.html")); err == nil {
			mux.Handle("GET /", spa(s.WebDir))
		} else {
			s.Log.Warn("dashboard not built; serving the API only", "web_dir", s.WebDir)
		}
	}
	return metrics.Instrument(mux)
}

func (s *Server) config(w http.ResponseWriter, _ *http.Request) {
	kpis := map[model.KPI]model.KPIInfo{}
	for _, k := range model.AllKPIs {
		kpis[k] = k.Info()
	}
	writeJSON(w, 200, map[string]any{
		"llm_enabled": s.Assistant.Enabled(),
		"llm_model":   s.Assistant.Model(),
		"embedder":    s.Embedder,
		"storage":     s.Storage,
		"simulator":   s.Faults != nil,
		"kpis":        kpis,
	})
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	sum, err := s.Insight.Summary(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, sum)
}

func (s *Server) cells(w http.ResponseWriter, r *http.Request) {
	cells, err := s.Insight.Cells(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, cells)
}

func (s *Server) cell(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 {
		writeError(w, 400, "cell id must be a positive number")
		return
	}
	history := 180
	if v := r.URL.Query().Get("history"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 900 {
			history = n
		}
	}
	d, err := s.Insight.Cell(r.Context(), id, history)
	if errors.Is(err, insight.ErrNotFound) {
		writeError(w, 404, "no data for that cell")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, d)
}

func (s *Server) anomalies(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AnomalyFilter{Limit: 50}
	switch st := q.Get("status"); st {
	case "", "open":
		f.Status = model.StatusOpen
	case "cleared":
		f.Status = model.StatusCleared
	case "all":
	default:
		writeError(w, 400, "status must be open, cleared or all")
		return
	}
	if v := q.Get("cell_id"); v != "" {
		id, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, 400, "cell_id must be a number")
			return
		}
		f.CellID = id
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			f.Limit = n
		}
	}
	list, err := s.Insight.Anomalies(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	var req assistant.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, 400, "invalid JSON body")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	start := time.Now()
	resp, err := s.Assistant.Ask(ctx, req)
	if errors.Is(err, assistant.ErrBadRequest) {
		writeError(w, 400, err.Error())
		return
	}
	if err != nil {
		s.Log.Error("assistant failed", "err", err)
		writeError(w, 502, err.Error())
		return
	}
	s.Log.Info("assistant answered", "tools", len(resp.ToolCalls), "offline", resp.Offline, "took", time.Since(start).Round(time.Millisecond))
	writeJSON(w, 200, resp)
}

func (s *Server) listFaults(w http.ResponseWriter, _ *http.Request) {
	if s.Faults == nil {
		writeError(w, 404, "the simulator is not running in this process")
		return
	}
	faults := s.Faults.ActiveFaults()
	if faults == nil {
		faults = []sim.Fault{}
	}
	writeJSON(w, 200, faults)
}

func (s *Server) injectFault(w http.ResponseWriter, r *http.Request) {
	if s.Faults == nil {
		writeError(w, 404, "the simulator is not running in this process")
		return
	}
	var req struct {
		CellID        int    `json:"cell_id"`
		Kind          string `json:"kind"`
		DurationTicks int    `json:"duration_ticks"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, 400, "invalid JSON body")
		return
	}
	kind, err := sim.ParseFaultKind(req.Kind)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if err := s.Faults.InjectFault(req.CellID, kind, req.DurationTicks); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	s.Log.Info("fault injected", "cell", req.CellID, "kind", kind)
	writeJSON(w, 202, map[string]any{"status": "injected", "cell_id": req.CellID, "kind": kind})
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("request failed", "err", err)
	writeError(w, 500, "internal error")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// spa serves the built dashboard and falls back to index.html for client-side routes.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")))
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		files.ServeHTTP(w, r)
	})
}
