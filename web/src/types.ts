// These mirror the JSON returned by the Go API (internal/insight, internal/model, internal/assistant).

export type KPI = 'prb_util' | 'rrc_success' | 'drop_rate' | 'dl_throughput';
export const KPIS: KPI[] = ['prb_util', 'rrc_success', 'drop_rate', 'dl_throughput'];

export type Health = 'ok' | 'minor' | 'major' | 'critical';
export type Severity = Exclude<Health, 'ok'>;

export interface Sample {
  cell_id: number;
  ts: string;
  prb_util: number;
  rrc_success: number;
  drop_rate: number;
  dl_throughput: number;
}

export interface CellStatus {
  cell_id: number;
  name: string;
  site: string;
  sector: number;
  latest: Sample;
  health: Health;
  degraded_kpis: KPI[];
}

export interface Anomaly {
  id: string;
  cell_id: number;
  cell_name: string;
  kpi: KPI;
  severity: Severity;
  status: 'open' | 'cleared';
  started_at: string;
  last_seen: string;
  cleared_at?: string;
  baseline: number;
  worst: number;
  score: number;
}

export interface Summary {
  cells: number;
  healthy: number;
  degraded: number;
  open_anomalies: Record<Severity | 'total', number>;
  open_by_kpi: Partial<Record<KPI, number>>;
  averages: Record<KPI, number>;
  worst_cells: CellStatus[];
  updated_at: string;
}

export interface CellDetail {
  cell: CellStatus;
  history: Sample[];
  anomalies: Anomaly[];
  site_cells: CellStatus[];
}

export interface KPIInfo {
  label: string;
  unit: string;
  higher_is_better: boolean;
}

export interface AppConfig {
  llm_enabled: boolean;
  llm_model: string;
  embedder: string;
  storage: string;
  simulator: boolean;
  kpis: Record<KPI, KPIInfo>;
}

export interface ChatTurn {
  role: 'user' | 'assistant';
  content: string;
}

export interface AskResponse {
  answer: string;
  tool_calls: { name: string; input: unknown; is_error: boolean }[];
  sources: { source: string; title: string; score: number }[];
  model: string;
  offline: boolean;
}

export type FaultKind = 'congestion' | 'interference' | 'hardware';
