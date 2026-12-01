# RAN Insight

**AI-assisted KPI assurance for a radio access network (RAN).** Go microservices stream cell-level KPIs
through Kafka into PostgreSQL, flag cells that start to degrade, and an LLM assistant answers questions
about network health using live data (tool calling) and a knowledge base of KPI definitions and runbooks (RAG).

The network is simulated: 500 LTE/5G cells on 167 three-sector sites, with a daily traffic cycle and
injected faults (congestion, uplink interference and site-wide hardware/transport faults).

![stack](https://img.shields.io/badge/Go-1.27-00ADD8) ![stack](https://img.shields.io/badge/Kafka-KRaft-231F20)
![stack](https://img.shields.io/badge/PostgreSQL-pgvector-336791) ![stack](https://img.shields.io/badge/LLM-Claude-D97757)
![stack](https://img.shields.io/badge/React-TypeScript-3178C6) ![stack](https://img.shields.io/badge/Kubernetes-ready-326CE5)

## What it does

- **Streams KPIs.** A simulator publishes PRB utilisation, RRC setup success rate, call drop rate and DL user
  throughput for every cell, once per second, to Kafka (keyed by cell, so each cell stays in order).
- **Detects degradation.** The ingest service stores samples in PostgreSQL and scores each cell's KPIs against
  that cell's own rolling baseline (EWMA mean and variance). Anomalies open, escalate and clear with severity levels.
- **Explains it.** The assistant (Claude) calls tools that read live KPIs, anomalies and site context, retrieves
  the relevant runbook sections from pgvector, and answers questions like *"Why is CELL-214 dropping calls?"*
  with numbers and next steps, citing its sources.
- **Shows it.** A React + TypeScript dashboard with a live cell map, anomaly table, per-cell KPI trends with
  baselines, fault injection for demos, and the assistant chat.
- **Runs anywhere.** One command with no dependencies, Docker Compose for the full stack, or Kubernetes.

## Architecture

```mermaid
flowchart LR
    SIM[simulator<br/>Go] -- KPI samples<br/>keyed by cell --> K[(Kafka<br/>ran.kpi.samples)]
    K --> ING[ingest<br/>Go: store + detect]
    ING -- samples, anomalies --> PG[(PostgreSQL<br/>+ pgvector)]
    API[api<br/>Go: REST + assistant] --> PG
    API -- tool calls loop --> LLM[Claude API]
    API -- embeddings --> VOY[Voyage AI]
    UI[dashboard<br/>React + TS] --> API
    PROM[Prometheus] -. /metrics .-> SIM & ING & API
```

All three services are the same Go binary (`ran-insight simulate | ingest | api`), built into one container image.
`ran-insight all` runs all three in one process with an in-memory bus and store, which is how you run it
locally without Docker.

## Quick start (no Docker)

Requirements: Go 1.27+ and Node.js 20+.

```bash
cd web && npm ci && npm run build && cd ..
go run ./cmd/ran-insight all
```

Open <http://localhost:8080>. Baselines warm up in about 30 seconds, after which random faults start showing up.
Click any cell and use **Inject fault** to trigger one yourself (a hardware fault takes out the whole site).

To use the LLM, set `ANTHROPIC_API_KEY` before starting. Without it the assistant runs in **offline mode**:
it still retrieves the right document and shows live status, but doesn't call a model. Set `VOYAGE_API_KEY`
to use Voyage AI embeddings instead of the built-in offline embedder.

For dashboard development with hot reload, run `npm run dev` in `web/` (it proxies `/api` to `:8080`).

## Full stack with Docker Compose

```bash
cp .env.example .env    # optional: add ANTHROPIC_API_KEY / VOYAGE_API_KEY
docker compose -f deploy/docker-compose.yml --env-file .env up --build
```

Runs Kafka (KRaft, single node), PostgreSQL with pgvector, the simulator, ingest and API services, and Prometheus
(<http://localhost:9090>).

## Kubernetes

```bash
docker build -t ran-insight:local .
kind load docker-image ran-insight:local        # or push to your registry and edit kustomization.yaml
kubectl create namespace ran-insight
kubectl -n ran-insight create secret generic ran-insight-secrets \
  --from-literal=POSTGRES_PASSWORD=change-me \
  --from-literal=DATABASE_URL='postgres://ran:change-me@postgres:5432/ran?sslmode=disable' \
  --from-literal=ANTHROPIC_API_KEY='' --from-literal=VOYAGE_API_KEY=''
kubectl apply -k deploy/k8s
kubectl -n ran-insight port-forward svc/api 8080:80
```

The manifests run the simulator (1 replica), ingest (2 replicas, scales to the 6 Kafka partitions) and the API
(2 replicas, stateless), with probes, resource limits and read-only root filesystems.

## How anomaly detection works

Every (cell, KPI) series keeps an exponentially weighted moving average and variance. Each new sample gets a
**score**: how many standard deviations it sits from the baseline *in the direction that is bad for that KPI*
(a rise in drop rate, a fall in throughput). Improvements are never flagged.

- An anomaly **opens** after 3 consecutive samples scoring 3σ or more, so single spikes are ignored.
- While it is open, the baseline is **frozen**, so a long fault doesn't become the new normal.
- It **clears** after 5 consecutive samples below 1.5σ.
- Severity: minor (3-5σ), major (5-8σ), critical (8σ+). It can escalate, never de-escalate.
- Each KPI has a minimum standard deviation, so a very stable cell doesn't alarm on tiny changes.

**Measured accuracy.** `internal/sim/eval_test.go` runs the full 500-cell network for 2,000 ticks with random
faults and scores the detector against the simulator's ground truth:

| Metric | Result |
|---|---|
| Faults injected | 487 (congestion, interference, hardware) |
| Precision (anomalies that matched a real fault) | **0.999** |
| Recall (faults that were detected) | **0.994** |

These numbers are on simulated data, where faults are clean and noise is Gaussian. Real network data is messier.

## How the assistant works

1. **Retrieve.** The question is embedded and the 4 closest knowledge-base chunks are fetched from pgvector
   (cosine distance). The knowledge base (`docs/kb/`) holds KPI definitions, troubleshooting runbooks and a
   description of the detector. It is chunked by markdown heading and re-indexed at start-up.
2. **Reason with tools.** The chunks and the question go to Claude (`claude-opus-5-5` by default) with five tools:

   | Tool | What it returns |
   |---|---|
   | `get_network_summary` | Healthy/degraded counts, open anomalies, averages, worst cells |
   | `get_cell` | Latest KPIs, min/mean/max over recent samples, anomalies with baselines, the other sectors on the site |
   | `list_anomalies` | Open or cleared anomalies, optionally for one cell |
   | `rank_cells` | Best or worst cells for a KPI |
   | `search_knowledge_base` | More runbook or definition chunks |

   The Go code runs the loop itself on the Messages API: it executes each tool call against live data, returns
   all results in one message, and stops at the final answer or after 8 turns.
3. **Answer.** The dashboard shows the answer with its citations, plus which tools were called and which
   documents were used.

Design choices: the system prompt and tool list are fixed, so they are prompt-cached; tool inputs are validated
in Go; safety refusals are handled, with server-side model fallback enabled where the model supports it; and
everything degrades gracefully (offline mode without an API key, offline embedder if Voyage is unavailable).

## Configuration

| Variable | Default | Used by |
|---|---|---|
| `KAFKA_BROKERS` | *(none: in-memory bus)* | simulate, ingest, all |
| `KAFKA_TOPIC` / `KAFKA_GROUP` | `ran.kpi.samples` / `ran-insight-ingest` | simulate, ingest |
| `DATABASE_URL` | *(none: in-memory store)* | ingest, api, all |
| `CELLS` / `TICK` / `FAULT_RATE` / `SEED` | `500` / `1s` / `0.0004` / random | simulate |
| `RETENTION` | `6h` | ingest (deletes older samples) |
| `HTTP_ADDR` / `METRICS_ADDR` | `:8080` / `:9091` | api / simulate, ingest |
| `ANTHROPIC_API_KEY` | *(none: offline mode)* | api |
| `LLM_MODEL` / `LLM_EFFORT` | `claude-opus-5-5` / `medium` | api |
| `LLM_ENABLED` | auto | api (`true` to use other SDK credentials, `false` to force offline) |
| `VOYAGE_API_KEY` / `EMBED_MODEL` | *(none: offline embedder)* / `voyage-3.5` | api |
| `WEB_DIR` / `KB_DIR` | `web/dist` / `docs/kb` | api |

## REST API

| Method | Path | Description |
|---|---|---|
| GET | `/api/summary` | Network summary |
| GET | `/api/cells` | Every cell with its latest sample and health |
| GET | `/api/cells/{id}?history=180` | One cell: history, anomalies, site sectors |
| GET | `/api/anomalies?status=open\|cleared\|all&cell_id=&limit=` | Anomalies, newest first |
| POST | `/api/assistant` | `{"question": "...", "history": [...], "cell_id": 214}` |
| GET/POST | `/api/sim/faults` | List or inject faults (only when the simulator runs in-process) |
| GET | `/api/config`, `/healthz`, `/readyz`, `/metrics` | Config, probes, Prometheus |

## Observability

Every service exposes Prometheus metrics: samples published and ingested, ingest batch latency, anomaly events
by KPI and severity, open anomalies, assistant requests, tool calls and latency, and HTTP request rates and
latency by route.

## Project layout

```
cmd/ran-insight/     entry point and subcommands
internal/
  model/             domain types (KPIs, samples, anomalies)
  sim/               network simulator and fault injection, plus the detector accuracy evaluation
  detect/            EWMA baseline anomaly detector
  bus/               Kafka and in-memory transport
  store/             PostgreSQL (+pgvector) and in-memory storage
  ingest/            store-and-detect pipeline
  insight/           read models used by the API and the assistant's tools
  rag/               chunking, embedders (Voyage, offline), vector index
  assistant/         Claude tool-calling loop and tools
  api/               HTTP API and dashboard serving
  metrics/           Prometheus metrics
docs/kb/             knowledge base for RAG
web/                 React + TypeScript dashboard (Vite)
deploy/              Docker Compose, Prometheus, Kubernetes manifests
```

## Testing

```bash
go test ./...            # unit tests, the fake-Claude tool loop test, and the detector evaluation
go test -short ./...     # skip the evaluation
cd web && npm run build  # typecheck and build the dashboard
```

The assistant test runs the full tool-calling loop against a fake Claude server, so it needs no API key
and costs nothing. CI (GitHub Actions) runs formatting, vet, race-enabled tests, golangci-lint, the dashboard
build and the container build, and pushes the image to GHCR on `main`.

## Limitations and next steps

- The data is simulated. The next step would be ingesting real PM counters (e.g. 3GPP XML/CSV PM files).
- Detector state is in memory, so after an ingest restart baselines re-learn during warm-up.
  Persisting baselines would remove that gap.
- The detector catches sudden degradation, not slow drift over days. A seasonal model per hour of day would help.
- PostgreSQL holds time series in a plain table with retention. TimescaleDB or a dedicated TSDB would scale further.

## License

MIT
