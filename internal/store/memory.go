package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/kherasam18/ran-insight/internal/model"
)

// Memory keeps a bounded history per cell. Safe for concurrent use.
type Memory struct {
	mu         sync.RWMutex
	maxPerCell int
	history    map[int][]model.Sample
	anomalies  map[string]model.Anomaly
	maxAnom    int
	chunks     []model.Chunk
}

// NewMemory keeps up to historyPerCell samples per cell and the newest 5000 anomalies.
func NewMemory(historyPerCell int) *Memory {
	if historyPerCell <= 0 {
		historyPerCell = 900
	}
	return &Memory{
		maxPerCell: historyPerCell,
		history:    make(map[int][]model.Sample),
		anomalies:  make(map[string]model.Anomaly),
		maxAnom:    5000,
	}
}

func (m *Memory) SaveSamples(_ context.Context, samples []model.Sample) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range samples {
		h := m.history[s.CellID]
		if n := len(h); n > 0 && !s.Time.After(h[n-1].Time) {
			continue // duplicate or out of order
		}
		h = append(h, s)
		if len(h) > m.maxPerCell {
			h = append(h[:0], h[len(h)-m.maxPerCell:]...)
		}
		m.history[s.CellID] = h
	}
	return nil
}

func (m *Memory) LatestSamples(_ context.Context) ([]model.Sample, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]model.Sample, 0, len(m.history))
	for _, h := range m.history {
		if len(h) > 0 {
			out = append(out, h[len(h)-1])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CellID < out[j].CellID })
	return out, nil
}

func (m *Memory) CellHistory(_ context.Context, cellID, limit int) ([]model.Sample, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h := m.history[cellID]
	if limit > 0 && len(h) > limit {
		h = h[len(h)-limit:]
	}
	return append([]model.Sample(nil), h...), nil
}

// Prune is a no-op: the memory store already caps history per cell.
func (m *Memory) Prune(context.Context, time.Time) error { return nil }

func (m *Memory) UpsertAnomaly(_ context.Context, a model.Anomaly) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.anomalies[a.ID] = a
	if len(m.anomalies) > m.maxAnom {
		m.evictOldestCleared()
	}
	return nil
}

func (m *Memory) evictOldestCleared() {
	var oldestID string
	var oldest time.Time
	for id, a := range m.anomalies {
		if a.Status == model.StatusCleared && (oldestID == "" || a.StartedAt.Before(oldest)) {
			oldestID, oldest = id, a.StartedAt
		}
	}
	if oldestID != "" {
		delete(m.anomalies, oldestID)
	}
}

func (m *Memory) ListAnomalies(_ context.Context, f AnomalyFilter) ([]model.Anomaly, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []model.Anomaly
	for _, a := range m.anomalies {
		if (f.CellID == 0 || a.CellID == f.CellID) && (f.Status == "" || a.Status == f.Status) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.After(out[j].StartedAt)
		}
		return out[i].ID > out[j].ID
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (m *Memory) ReplaceChunks(_ context.Context, chunks []model.Chunk) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.chunks = append([]model.Chunk(nil), chunks...)
	return nil
}

func (m *Memory) SearchChunks(_ context.Context, query []float32, k int) ([]model.ScoredChunk, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	scored := make([]model.ScoredChunk, 0, len(m.chunks))
	for _, c := range m.chunks {
		scored = append(scored, model.ScoredChunk{Chunk: c, Score: Cosine(query, c.Embedding)})
	}
	sort.Slice(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	if k > 0 && len(scored) > k {
		scored = scored[:k]
	}
	return scored, nil
}

func (m *Memory) Close() {}
