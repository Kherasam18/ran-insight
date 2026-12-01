// Package store persists KPI samples, anomalies and knowledge-base chunks.
// Postgres (with the pgvector extension) is used in a real deployment;
// the in-memory store runs everything in one process.
package store

import (
	"context"
	"math"
	"time"

	"github.com/kherasam18/ran-insight/internal/model"
)

// AnomalyFilter narrows ListAnomalies. Zero values mean "any".
type AnomalyFilter struct {
	CellID int
	Status model.AnomalyStatus
	Limit  int
}

// Store is implemented by Memory and Postgres.
type Store interface {
	// SaveSamples stores a batch. Saving the same sample twice is a no-op.
	SaveSamples(ctx context.Context, samples []model.Sample) error
	// LatestSamples returns the newest sample for every cell, ordered by cell ID.
	LatestSamples(ctx context.Context) ([]model.Sample, error)
	// CellHistory returns up to limit recent samples for a cell, oldest first.
	CellHistory(ctx context.Context, cellID, limit int) ([]model.Sample, error)
	// Prune deletes samples older than before.
	Prune(ctx context.Context, before time.Time) error

	// UpsertAnomaly inserts or updates an anomaly by ID.
	UpsertAnomaly(ctx context.Context, a model.Anomaly) error
	// ListAnomalies returns anomalies, newest first.
	ListAnomalies(ctx context.Context, f AnomalyFilter) ([]model.Anomaly, error)

	// ReplaceChunks swaps the whole knowledge base for chunks.
	ReplaceChunks(ctx context.Context, chunks []model.Chunk) error
	// SearchChunks returns the k chunks most similar to the query embedding.
	SearchChunks(ctx context.Context, query []float32, k int) ([]model.ScoredChunk, error)

	Close()
}

// Cosine returns the cosine similarity of two vectors (0 if either is empty or lengths differ).
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
