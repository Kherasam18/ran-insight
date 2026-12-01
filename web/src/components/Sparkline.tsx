import type { KPI, Sample } from '../types';
import { fmtKPI, KPI_SHORT } from '../format';

interface Props {
  kpi: KPI;
  history: Sample[];
  baseline?: number; // baseline of an open anomaly on this KPI, drawn as a dashed line
  degraded: boolean;
}

const W = 240;
const H = 56;

export function Sparkline({ kpi, history, baseline, degraded }: Props) {
  const values = history.map((s) => s[kpi]);
  const last = values.at(-1);
  if (values.length < 2 || last === undefined) {
    return (
      <div className="spark">
        <div className="spark-head">
          <span>{KPI_SHORT[kpi]}</span>
        </div>
        <div className="muted small">Waiting for data…</div>
      </div>
    );
  }

  const all = baseline !== undefined ? [...values, baseline] : values;
  let lo = Math.min(...all);
  let hi = Math.max(...all);
  if (hi - lo < 1e-6) {
    hi += 1;
    lo -= 1;
  }
  const pad = (hi - lo) * 0.1;
  lo -= pad;
  hi += pad;
  const x = (i: number) => (i / (values.length - 1)) * W;
  const y = (v: number) => H - ((v - lo) / (hi - lo)) * H;
  const points = values.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(' ');

  return (
    <div className={`spark ${degraded ? 'spark-bad' : ''}`}>
      <div className="spark-head">
        <span>{KPI_SHORT[kpi]}</span>
        <strong>{fmtKPI(kpi, last)}</strong>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`${KPI_SHORT[kpi]} trend`}>
        {baseline !== undefined && (
          <line x1={0} x2={W} y1={y(baseline)} y2={y(baseline)} className="spark-baseline" />
        )}
        <polyline points={points} className="spark-line" vectorEffect="non-scaling-stroke" />
      </svg>
      {baseline !== undefined && <div className="spark-foot">baseline {fmtKPI(kpi, baseline)}</div>}
    </div>
  );
}
