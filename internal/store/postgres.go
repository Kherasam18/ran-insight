package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kherasam18/ran-insight/internal/model"
)

const schema = `
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS kpi_samples (
	cell_id       integer          NOT NULL,
	ts            timestamptz      NOT NULL,
	prb_util      double precision NOT NULL,
	rrc_success   double precision NOT NULL,
	drop_rate     double precision NOT NULL,
	dl_throughput double precision NOT NULL,
	PRIMARY KEY (cell_id, ts)
);
CREATE INDEX IF NOT EXISTS kpi_samples_ts_idx ON kpi_samples (ts);

-- One row per cell with its newest sample, so the dashboard never scans history.
CREATE TABLE IF NOT EXISTS cell_latest (
	cell_id       integer PRIMARY KEY,
	ts            timestamptz      NOT NULL,
	prb_util      double precision NOT NULL,
	rrc_success   double precision NOT NULL,
	drop_rate     double precision NOT NULL,
	dl_throughput double precision NOT NULL
);

CREATE TABLE IF NOT EXISTS anomalies (
	id         text PRIMARY KEY,
	cell_id    integer          NOT NULL,
	kpi        text             NOT NULL,
	severity   text             NOT NULL,
	status     text             NOT NULL,
	started_at timestamptz      NOT NULL,
	last_seen  timestamptz      NOT NULL,
	cleared_at timestamptz,
	baseline   double precision NOT NULL,
	worst      double precision NOT NULL,
	score      double precision NOT NULL
);
CREATE INDEX IF NOT EXISTS anomalies_status_idx ON anomalies (status, started_at DESC);
CREATE INDEX IF NOT EXISTS anomalies_cell_idx ON anomalies (cell_id, started_at DESC);

-- Embedding dimensions depend on the embedder in use, so the column is left untyped.
-- The whole corpus is replaced at start-up, so every row always has the same dimensions.
CREATE TABLE IF NOT EXISTS doc_chunks (
	id        text PRIMARY KEY,
	source    text   NOT NULL,
	title     text   NOT NULL,
	content   text   NOT NULL,
	embedding vector NOT NULL
);
`

// Postgres stores everything in PostgreSQL with the pgvector extension.
type Postgres struct {
	pool *pgxpool.Pool
}

// NewPostgres connects, waits for the database (up to 60s) and applies the schema.
func NewPostgres(ctx context.Context, url string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		err = pool.Ping(ctx)
		if err == nil {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("connect to postgres: %w", err)
		}
		time.Sleep(2 * time.Second)
	}
	if _, err := pool.Exec(ctx, schema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Postgres{pool: pool}, nil
}

type sampleColumns struct {
	cells                []int32
	ts                   []time.Time
	prb, rrc, drop, thpt []float64
}

func columns(samples []model.Sample) sampleColumns {
	var c sampleColumns
	for _, s := range samples {
		c.cells = append(c.cells, int32(s.CellID))
		c.ts = append(c.ts, s.Time)
		c.prb = append(c.prb, s.PRBUtil)
		c.rrc = append(c.rrc, s.RRCSuccess)
		c.drop = append(c.drop, s.DropRate)
		c.thpt = append(c.thpt, s.DLThroughput)
	}
	return c
}

// SaveSamples inserts with ON CONFLICT DO NOTHING, so replayed Kafka messages are harmless.
func (p *Postgres) SaveSamples(ctx context.Context, samples []model.Sample) error {
	if len(samples) == 0 {
		return nil
	}
	// cell_latest can only be updated once per row in one statement, so keep the newest per cell.
	newest := map[int]model.Sample{}
	for _, s := range samples {
		if cur, ok := newest[s.CellID]; !ok || s.Time.After(cur.Time) {
			newest[s.CellID] = s
		}
	}
	latest := make([]model.Sample, 0, len(newest))
	for _, s := range newest {
		latest = append(latest, s)
	}

	all, last := columns(samples), columns(latest)
	batch := &pgx.Batch{}
	batch.Queue(`
		INSERT INTO kpi_samples (cell_id, ts, prb_util, rrc_success, drop_rate, dl_throughput)
		SELECT * FROM unnest($1::int[], $2::timestamptz[], $3::float8[], $4::float8[], $5::float8[], $6::float8[])
		ON CONFLICT DO NOTHING`,
		all.cells, all.ts, all.prb, all.rrc, all.drop, all.thpt)
	batch.Queue(`
		INSERT INTO cell_latest (cell_id, ts, prb_util, rrc_success, drop_rate, dl_throughput)
		SELECT * FROM unnest($1::int[], $2::timestamptz[], $3::float8[], $4::float8[], $5::float8[], $6::float8[])
		ON CONFLICT (cell_id) DO UPDATE SET
			ts = EXCLUDED.ts, prb_util = EXCLUDED.prb_util, rrc_success = EXCLUDED.rrc_success,
			drop_rate = EXCLUDED.drop_rate, dl_throughput = EXCLUDED.dl_throughput
		WHERE cell_latest.ts < EXCLUDED.ts`,
		last.cells, last.ts, last.prb, last.rrc, last.drop, last.thpt)
	return p.pool.SendBatch(ctx, batch).Close()
}

const sampleCols = `cell_id, ts, prb_util, rrc_success, drop_rate, dl_throughput`

func scanSamples(rows pgx.Rows) ([]model.Sample, error) {
	defer rows.Close()
	var out []model.Sample
	for rows.Next() {
		var s model.Sample
		if err := rows.Scan(&s.CellID, &s.Time, &s.PRBUtil, &s.RRCSuccess, &s.DropRate, &s.DLThroughput); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (p *Postgres) LatestSamples(ctx context.Context) ([]model.Sample, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+sampleCols+` FROM cell_latest ORDER BY cell_id`)
	if err != nil {
		return nil, err
	}
	return scanSamples(rows)
}

func (p *Postgres) CellHistory(ctx context.Context, cellID, limit int) ([]model.Sample, error) {
	if limit <= 0 {
		limit = 300
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+sampleCols+` FROM (
			SELECT `+sampleCols+` FROM kpi_samples WHERE cell_id = $1 ORDER BY ts DESC LIMIT $2
		) recent ORDER BY ts`, cellID, limit)
	if err != nil {
		return nil, err
	}
	return scanSamples(rows)
}

func (p *Postgres) Prune(ctx context.Context, before time.Time) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM kpi_samples WHERE ts < $1`, before)
	return err
}

func (p *Postgres) UpsertAnomaly(ctx context.Context, a model.Anomaly) error {
	_, err := p.pool.Exec(ctx, `
		INSERT INTO anomalies (id, cell_id, kpi, severity, status, started_at, last_seen, cleared_at, baseline, worst, score)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (id) DO UPDATE SET
			severity = EXCLUDED.severity, status = EXCLUDED.status, last_seen = EXCLUDED.last_seen,
			cleared_at = EXCLUDED.cleared_at, worst = EXCLUDED.worst, score = EXCLUDED.score`,
		a.ID, a.CellID, string(a.KPI), string(a.Severity), string(a.Status),
		a.StartedAt, a.LastSeen, a.ClearedAt, a.Baseline, a.Worst, a.Score)
	return err
}

func (p *Postgres) ListAnomalies(ctx context.Context, f AnomalyFilter) ([]model.Anomaly, error) {
	var where []string
	var args []any
	if f.CellID != 0 {
		args = append(args, f.CellID)
		where = append(where, "cell_id = $"+strconv.Itoa(len(args)))
	}
	if f.Status != "" {
		args = append(args, string(f.Status))
		where = append(where, "status = $"+strconv.Itoa(len(args)))
	}
	q := `SELECT id, cell_id, kpi, severity, status, started_at, last_seen, cleared_at, baseline, worst, score FROM anomalies`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY started_at DESC, id DESC"
	if f.Limit > 0 {
		args = append(args, f.Limit)
		q += " LIMIT $" + strconv.Itoa(len(args))
	}
	rows, err := p.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Anomaly
	for rows.Next() {
		var a model.Anomaly
		var kpi, sev, status string
		if err := rows.Scan(&a.ID, &a.CellID, &kpi, &sev, &status, &a.StartedAt, &a.LastSeen,
			&a.ClearedAt, &a.Baseline, &a.Worst, &a.Score); err != nil {
			return nil, err
		}
		a.KPI, a.Severity, a.Status = model.KPI(kpi), model.Severity(sev), model.AnomalyStatus(status)
		a.CellName = model.CellName(a.CellID)
		out = append(out, a)
	}
	return out, rows.Err()
}

// vectorLiteral formats an embedding as pgvector's text form, e.g. [0.1,0.2].
func vectorLiteral(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

func (p *Postgres) ReplaceChunks(ctx context.Context, chunks []model.Chunk) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(ctx, `DELETE FROM doc_chunks`); err != nil {
		return err
	}
	for _, c := range chunks {
		if len(c.Embedding) == 0 {
			return errors.New("chunk " + c.ID + " has no embedding")
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO doc_chunks (id, source, title, content, embedding) VALUES ($1, $2, $3, $4, $5::vector)`,
			c.ID, c.Source, c.Title, c.Content, vectorLiteral(c.Embedding)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SearchChunks ranks by cosine distance (pgvector's <=> operator).
func (p *Postgres) SearchChunks(ctx context.Context, query []float32, k int) ([]model.ScoredChunk, error) {
	if k <= 0 {
		k = 4
	}
	rows, err := p.pool.Query(ctx, `
		SELECT id, source, title, content, 1 - (embedding <=> $1::vector) AS score
		FROM doc_chunks ORDER BY embedding <=> $1::vector LIMIT $2`, vectorLiteral(query), k)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ScoredChunk
	for rows.Next() {
		var c model.ScoredChunk
		if err := rows.Scan(&c.ID, &c.Source, &c.Title, &c.Content, &c.Score); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (p *Postgres) Close() { p.pool.Close() }
