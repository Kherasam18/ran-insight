import type { Anomaly } from '../types';
import { ago, fmtKPI, KPI_SHORT } from '../format';

interface Props {
  anomalies: Anomaly[] | null;
  onSelect: (cellId: number) => void;
}

export function AnomalyTable({ anomalies, onSelect }: Props) {
  if (!anomalies) return <p className="muted">Loading…</p>;
  if (anomalies.length === 0) return <p className="muted">No open anomalies. Every cell is within its baseline.</p>;
  const now = Date.now();
  return (
    <div className="table-wrap">
      <table className="anomalies">
        <thead>
          <tr>
            <th>Cell</th>
            <th>KPI</th>
            <th>Severity</th>
            <th className="num">Baseline</th>
            <th className="num">Worst</th>
            <th className="num">Score</th>
            <th>Started</th>
          </tr>
        </thead>
        <tbody>
          {anomalies.map((a) => (
            <tr key={a.id} onClick={() => onSelect(a.cell_id)} tabIndex={0}
                onKeyDown={(e) => e.key === 'Enter' && onSelect(a.cell_id)}>
              <td className="mono">{a.cell_name}</td>
              <td>{KPI_SHORT[a.kpi]}</td>
              <td><span className={`sev sev-${a.severity}`}>{a.severity}</span></td>
              <td className="num">{fmtKPI(a.kpi, a.baseline)}</td>
              <td className="num">{fmtKPI(a.kpi, a.worst)}</td>
              <td className="num">{a.score.toFixed(1)}σ</td>
              <td className="muted">{ago(a.started_at, now)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
