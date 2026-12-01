package rag

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/kherasam18/ran-insight/internal/model"
)

// ChunkStore is the part of store.Store the index needs.
type ChunkStore interface {
	ReplaceChunks(ctx context.Context, chunks []model.Chunk) error
	SearchChunks(ctx context.Context, query []float32, k int) ([]model.ScoredChunk, error)
}

// Index embeds the knowledge base into a ChunkStore and answers similarity searches.
type Index struct {
	Store    ChunkStore
	Embedder Embedder
}

// BuildFromDir reads every .md file in dir, chunks and embeds it, and replaces the stored corpus.
// It returns the number of chunks indexed.
func (ix *Index) BuildFromDir(ctx context.Context, dir string) (int, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return 0, err
	}
	if len(files) == 0 {
		return 0, fmt.Errorf("no markdown files in %s", dir)
	}
	sort.Strings(files)
	var chunks []model.Chunk
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return 0, err
		}
		chunks = append(chunks, ChunkMarkdown(filepath.Base(f), string(b), 1200)...)
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Title + "\n\n" + c.Content
	}
	vecs, err := ix.Embedder.EmbedDocuments(ctx, texts)
	if err != nil {
		return 0, fmt.Errorf("embed knowledge base: %w", err)
	}
	for i := range chunks {
		chunks[i].Embedding = vecs[i]
	}
	if err := ix.Store.ReplaceChunks(ctx, chunks); err != nil {
		return 0, fmt.Errorf("store knowledge base: %w", err)
	}
	return len(chunks), nil
}

// Search returns the k chunks closest to the query.
func (ix *Index) Search(ctx context.Context, query string, k int) ([]model.ScoredChunk, error) {
	q, err := ix.Embedder.EmbedQuery(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	return ix.Store.SearchChunks(ctx, q, k)
}
