import { useCallback, useEffect, useState } from 'react';
import { api } from './api';
import { usePoll } from './usePoll';
import type { AppConfig } from './types';
import { ago, KPI_SHORT } from './format';
import { SummaryBar } from './components/SummaryBar';
import { CellMap } from './components/CellMap';
import { CellPanel } from './components/CellPanel';
import { AnomalyTable } from './components/AnomalyTable';
import { Assistant } from './components/Assistant';

export default function App() {
  const [config, setConfig] = useState<AppConfig | null>(null);
  const [selected, setSelected] = useState<number | null>(null);
  const [pending, setPending] = useState<{ text: string; nonce: number } | null>(null);

  useEffect(() => {
    api.config().then(setConfig).catch(() => setConfig(null));
  }, []);

  const summary = usePoll(api.summary, 2000);
  const cells = usePoll(api.cells, 2000);
  const anomalies = usePoll(() => api.anomalies('open'), 3000);

  const select = useCallback((id: number) => setSelected(id), []);
  const ask = useCallback((text: string) => setPending({ text, nonce: Date.now() }), []);

  const connectionError = summary.error ?? cells.error;

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <span className="logo" aria-hidden>◢</span>
          <div>
            <h1>RAN Insight</h1>
            <div className="muted small">Network KPI assurance</div>
          </div>
        </div>
        <div className="pills">
          {connectionError ? (
            <span className="pill pill-bad">API unreachable: {connectionError}</span>
          ) : (
            summary.data && <span className="pill pill-live">Live · updated {ago(summary.data.updated_at)}</span>
          )}
          {config && (
            <>
              <span className="pill">Storage: {config.storage}</span>
              <span className="pill">Embeddings: {config.embedder}</span>
              <span className={`pill ${config.llm_enabled ? '' : 'pill-warn'}`}>
                LLM: {config.llm_enabled ? config.llm_model : 'off'}
              </span>
            </>
          )}
        </div>
      </header>

      <SummaryBar summary={summary.data} />

      <main className="layout">
        <div className="col">
          <section className="panel">
            <div className="panel-head">
              <h2>Cells</h2>
              <div className="legend">
                <span><i className="dot h-ok" /> healthy</span>
                <span><i className="dot h-minor" /> minor</span>
                <span><i className="dot h-major" /> major</span>
                <span><i className="dot h-critical" /> critical</span>
              </div>
            </div>
            {cells.data ? (
              <CellMap cells={cells.data} selected={selected} onSelect={select} />
            ) : (
              <p className="muted">Waiting for the first samples…</p>
            )}
          </section>

          <section className="panel">
            <div className="panel-head">
              <h2>Open anomalies</h2>
              {summary.data && (
                <div className="muted small">
                  {Object.entries(summary.data.open_by_kpi)
                    .map(([k, n]) => `${KPI_SHORT[k as keyof typeof KPI_SHORT]} ${n}`)
                    .join(' · ')}
                </div>
              )}
            </div>
            <AnomalyTable anomalies={anomalies.data} onSelect={select} />
          </section>
        </div>

        <div className="col">
          <section className="panel">
            {selected ? (
              <CellPanel cellId={selected} canInject={Boolean(config?.simulator)} onSelect={select} onAsk={ask} />
            ) : (
              <div>
                <h2>Most degraded cells</h2>
                {summary.data && summary.data.worst_cells.length > 0 ? (
                  <ul className="worst">
                    {summary.data.worst_cells.map((c) => (
                      <li key={c.cell_id}>
                        <button className="link" onClick={() => select(c.cell_id)}>
                          <span className={`dot h-${c.health}`} /> <span className="mono">{c.name}</span>
                          <span className="muted"> {c.degraded_kpis.map((k) => KPI_SHORT[k]).join(', ')}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="muted">No degraded cells. Select any cell on the map to see its KPIs.</p>
                )}
              </div>
            )}
          </section>

          <section className="panel panel-assistant">
            <Assistant config={config} selectedCell={selected} pendingQuestion={pending} />
          </section>
        </div>
      </main>

      <footer className="foot muted small">
        Simulated network · KPIs scored against each cell's own EWMA baseline · Go, Kafka, PostgreSQL + pgvector, Claude
      </footer>
    </div>
  );
}
