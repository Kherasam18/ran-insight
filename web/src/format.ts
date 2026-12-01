import type { KPI } from './types';

export const KPI_SHORT: Record<KPI, string> = {
  prb_util: 'PRB util',
  rrc_success: 'RRC success',
  drop_rate: 'Drop rate',
  dl_throughput: 'DL throughput',
};

export const KPI_UNIT: Record<KPI, string> = {
  prb_util: '%',
  rrc_success: '%',
  drop_rate: '%',
  dl_throughput: 'Mbps',
};

export function fmtKPI(kpi: KPI, v: number): string {
  const digits = kpi === 'drop_rate' || kpi === 'rrc_success' ? 2 : 1;
  return `${v.toFixed(digits)}${KPI_UNIT[kpi] === '%' ? '%' : ' Mbps'}`;
}

export function ago(iso: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s}s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m}m ago`;
  return `${Math.round(m / 60)}h ago`;
}
