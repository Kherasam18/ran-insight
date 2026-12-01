package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// Embedder turns text into vectors. Documents and queries are embedded separately because
// some models (Voyage among them) are trained to treat them differently.
type Embedder interface {
	Name() string
	EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error)
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
}

// ---------------------------------------------------------------------------
// Voyage AI (Anthropic's recommended embeddings provider)

// Voyage calls the Voyage AI embeddings API.
type Voyage struct {
	APIKey string
	Model  string
	URL    string
	HTTP   *http.Client
}

// NewVoyage returns a Voyage embedder. model defaults to voyage-3.5.
func NewVoyage(apiKey, model string) *Voyage {
	if model == "" {
		model = "voyage-3.5"
	}
	return &Voyage{
		APIKey: apiKey,
		Model:  model,
		URL:    "https://api.voyageai.com/v1/embeddings",
		HTTP:   &http.Client{Timeout: 30 * time.Second},
	}
}

func (v *Voyage) Name() string { return "voyage:" + v.Model }

func (v *Voyage) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	var out [][]float32
	for start := 0; start < len(texts); start += 64 {
		end := min(start+64, len(texts))
		vecs, err := v.embed(ctx, texts[start:end], "document")
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func (v *Voyage) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	vecs, err := v.embed(ctx, []string{text}, "query")
	if err != nil {
		return nil, err
	}
	return vecs[0], nil
}

func (v *Voyage) embed(ctx context.Context, texts []string, inputType string) ([][]float32, error) {
	body, _ := json.Marshal(map[string]any{"input": texts, "model": v.Model, "input_type": inputType})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+v.APIKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("voyage request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("voyage returned %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode voyage response: %w", err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("voyage returned %d embeddings for %d inputs", len(parsed.Data), len(texts))
	}
	out := make([][]float32, len(texts))
	for _, d := range parsed.Data {
		out[d.Index] = d.Embedding
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Offline fallback

// Hashing is a dependency-free fallback embedder: it hashes word unigrams and bigrams into a
// fixed-size vector (the "hashing trick"). It captures shared vocabulary, not meaning, so it is
// weaker than a real embedding model, but it lets the project run with no API keys.
type Hashing struct {
	Dims int
}

func (h Hashing) Name() string { return fmt.Sprintf("hashing-%d (offline)", h.dims()) }

func (h Hashing) dims() int {
	if h.Dims <= 0 {
		return 512
	}
	return h.Dims
}

func (h Hashing) EmbedDocuments(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = h.vector(t)
	}
	return out, nil
}

func (h Hashing) EmbedQuery(_ context.Context, text string) ([]float32, error) {
	return h.vector(text), nil
}

var stopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "by": true,
	"for": true, "from": true, "has": true, "how": true, "in": true, "is": true, "it": true, "its": true,
	"of": true, "on": true, "or": true, "that": true, "the": true, "this": true, "to": true, "was": true,
	"what": true, "when": true, "which": true, "why": true, "with": true, "does": true, "do": true, "can": true,
}

func tokenize(text string) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := words[:0]
	for _, w := range words {
		if !stopwords[w] && len(w) > 1 {
			out = append(out, w)
		}
	}
	return out
}

func (h Hashing) vector(text string) []float32 {
	dims := h.dims()
	counts := map[string]float64{}
	toks := tokenize(text)
	for i, t := range toks {
		counts[t]++
		if i > 0 {
			counts[toks[i-1]+" "+t] += 0.5
		}
	}
	v := make([]float64, dims)
	for term, c := range counts {
		f := fnv.New64a()
		f.Write([]byte(term))
		sum := f.Sum64()
		sign := 1.0
		if sum>>63 == 1 {
			sign = -1
		}
		v[sum%uint64(dims)] += sign * (1 + math.Log(c)) // sub-linear term frequency
	}
	var norm float64
	for _, x := range v {
		norm += x * x
	}
	norm = math.Sqrt(norm)
	out := make([]float32, dims)
	if norm == 0 {
		return out
	}
	for i, x := range v {
		out[i] = float32(x / norm)
	}
	return out
}
