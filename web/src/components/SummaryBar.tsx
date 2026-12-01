import type { Summary } from '../types';
import { fmtKPI } from '../format';

export function SummaryBar({ summary }: { summary: Summary | null }) {
  if (!summary) {
    return <div className="summary-bar muted">Loading network status…</div>;
  }
  const o = summary.open_anomalies;
  const healthyPct = summary.cells ? Math.round((summary.healthy / summary.cells) * 1000) / 10 : 0;
  return (
    <div className="summary-bar">
      <Stat label="Cells monitored" value={summary.cells.toString()} />
      <Stat label="Healthy" value={`${healthyPct}%`} sub={`${summary.degraded} degraded`} />
      <div className="stat">
        <div className="stat-label">Open anomalies</div>
        <div className="stat-value">{o.total}</div>
        <div className="sev-row">
          <span className="sev sev-critical">{o.critical} critical</span>
          <span className="sev sev-major">{o.major} major</span>
          <span className="sev sev-minor">{o.minor} minor</span>
        </div>
      </div>
      <Stat label="Avg PRB utilisation" value={fmtKPI('prb_util', summary.averages.prb_util)} />
      <Stat label="Avg RRC success" value={fmtKPI('rrc_success', summary.averages.rrc_success)} />
      <Stat label="Avg drop rate" value={fmtKPI('drop_rate', summary.averages.drop_rate)} />
      <Stat label="Avg DL throughput" value={fmtKPI('dl_throughput', summary.averages.dl_throughput)} />
    </div>
  );
}

function Stat({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="stat">
      <div className="stat-label">{label}</div>
      <div className="stat-value">{value}</div>
      {sub && <div className="stat-sub">{sub}</div>}
    </div>
  );
}
