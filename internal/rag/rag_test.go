package rag

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kherasam18/ran-insight/internal/store"
)

func TestChunkMarkdownUsesHeadings(t *testing.T) {
	doc := "# Runbook\n\nIntro.\n\n## Symptoms\n\nThroughput falls.\n\n## Actions\n\nRestart it.\n"
	chunks := ChunkMarkdown("rb.md", doc, 1200)
	if len(chunks) != 3 {
		t.Fatalf("want 3 chunks, got %d: %+v", len(chunks), chunks)
	}
	if chunks[1].Title != "Runbook > Symptoms" || !strings.Contains(chunks[1].Content, "Throughput falls") {
		t.Errorf("unexpected chunk: %+v", chunks[1])
	}
}

func TestChunkMarkdownSplitsLongSections(t *testing.T) {
	para := strings.Repeat("word ", 60) // ~300 chars
	doc := "# Long\n\n" + strings.Repeat(para+"\n\n", 10)
	chunks := ChunkMarkdown("long.md", doc, 1000)
	if len(chunks) < 3 {
		t.Fatalf("expected the section to be split, got %d chunks", len(chunks))
	}
	for _, c := range chunks {
		if len(c.Content) > 1000 {
			t.Errorf("chunk too long: %d chars", len(c.Content))
		}
	}
}

// Retrieval over the real knowledge base should find the obvious document for each question,
// even with the offline embedder.
func TestRetrievalOverKnowledgeBase(t *testing.T) {
	ctx := context.Background()
	ix := &Index{Store: store.NewMemory(0), Embedder: Hashing{}}
	n, err := ix.BuildFromDir(ctx, "../../docs/kb")
	if err != nil {
		t.Fatal(err)
	}
	if n < 10 {
		t.Fatalf("expected the knowledge base to produce at least 10 chunks, got %d", n)
	}
	cases := map[string]string{
		"What does RRC setup success rate measure?":                     "kpi-definitions.md",
		"every sector on the site degraded at once, transport alarm":    "runbook-hardware-transport.md",
		"external interference spectrum analyser":                       "runbook-interference.md",
		"PRB utilisation above 90% load balancing new carrier":          "runbook-congestion.md",
		"how is severity decided, standard deviations, baseline frozen": "anomaly-detection.md",
	}
	for q, want := range cases {
		hits, err := ix.Search(ctx, q, 3)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, h := range hits {
			if h.Source == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%q: want %s in top 3, got %s, %s, %s", q, want, hits[0].Source, hits[1].Source, hits[2].Source)
		}
	}
}

func TestVoyageRequestShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing bearer token")
		}
		var body struct {
			Input     []string `json:"input"`
			Model     string   `json:"model"`
			InputType string   `json:"input_type"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "voyage-3.5" || body.InputType != "query" || len(body.Input) != 1 {
			t.Errorf("unexpected request: %+v", body)
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2,0.3],"index":0}]}`))
	}))
	defer srv.Close()

	v := NewVoyage("test-key", "")
	v.URL = srv.URL
	vec, err := v.EmbedQuery(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if len(vec) != 3 {
		t.Fatalf("want 3 dims, got %d", len(vec))
	}
}
