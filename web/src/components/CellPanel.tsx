import { useState } from 'react';
import { api } from '../api';
import { usePoll } from '../usePoll';
import { KPIS, type FaultKind } from '../types';
import { ago, fmtKPI, KPI_SHORT } from '../format';
import { Sparkline } from './Sparkline';

interface Props {
  cellId: number;
  canInject: boolean;
  onSelect: (id: number) => void;
  onAsk: (question: string) => void;
}

export function CellPanel({ cellId, canInject, onSelect, onAsk }: Props) {
  const { data, error } = usePoll(() => api.cell(cellId), 2000, [cellId]);
  const [kind, setKind] = useState<FaultKind>('interference');
  const [note, setNote] = useState<string | null>(null);

  if (error && !data) return <p className="error">{error}</p>;
  if (!data || data.cell.cell_id !== cellId) return <p className="muted">Loading cell…</p>;

  const { cell, history, anomalies, site_cells } = data;
  const open = anomalies.filter((a) => a.status === 'open');
  const baselineFor = (k: string) => open.find((a) => a.kpi === k)?.baseline;

  const inject = async () => {
    try {
      await api.injectFault(cellId, kind);
      setNote(`Injected ${kind}${kind === 'hardware' ? ' on the whole site' : ''}. Watch the KPIs over the next few seconds.`);
    } catch (e) {
      setNote(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <div className="cell-panel">
      <div className="cell-title">
        <div>
          <h2 className="mono">{cell.name}</h2>
          <div className="muted small">{cell.site} · sector {cell.sector}</div>
        </div>
        <span className={`badge h-${cell.health}`}>{cell.health === 'ok' ? 'healthy' : cell.health}</span>
      </div>

      <div className="sparks">
        {KPIS.map((k) => (
          <Sparkline key={k} kpi={k} history={history} baseline={baselineFor(k)} degraded={cell.degraded_kpis.includes(k)} />
        ))}
      </div>

      <h3>Other sectors on {cell.site}</h3>
      <div className="siblings">
        {site_cells.map((s) => (
          <button key={s.cell_id} className={`sibling h-border-${s.health}`} onClick={() => onSelect(s.cell_id)}>
            <span className="mono">{s.name}</span>
            <span className={`dot h-${s.health}`} />
          </button>
        ))}
      </div>

      <h3>Recent anomalies</h3>
      {anomalies.length === 0 ? (
        <p className="muted small">None recorded for this cell.</p>
      ) : (
        <ul className="anomaly-list">
          {anomalies.slice(0, 6).map((a) => (
            <li key={a.id}>
              <span className={`sev sev-${a.severity}`}>{a.severity}</span>
              <span>{KPI_SHORT[a.kpi]}: {fmtKPI(a.kpi, a.worst)} vs {fmtKPI(a.kpi, a.baseline)}</span>
              <span className="muted">{a.status === 'open' ? `open, ${ago(a.started_at)}` : 'cleared'}</span>
            </li>
          ))}
        </ul>
      )}

      <div className="cell-actions">
        <button className="btn" onClick={() => onAsk(`What is wrong with ${cell.name} and what should I check?`)}>
          Ask the assistant about this cell
        </button>
        {canInject && (
          <div className="inject">
            <select value={kind} onChange={(e) => setKind(e.target.value as FaultKind)} aria-label="Fault type">
              <option value="interference">Interference</option>
              <option value="congestion">Congestion</option>
              <option value="hardware">Hardware (whole site)</option>
            </select>
            <button className="btn btn-ghost" onClick={inject}>Inject fault</button>
          </div>
        )}
      </div>
      {note && <p className="muted small">{note}</p>}
    </div>
  );
}
