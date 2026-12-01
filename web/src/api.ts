import type { Anomaly, AppConfig, AskResponse, CellDetail, CellStatus, ChatTurn, FaultKind, Summary } from './types';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error((body as { error?: string }).error ?? `${res.status} ${res.statusText}`);
  }
  return body as T;
}

export const api = {
  config: () => request<AppConfig>('/api/config'),
  summary: () => request<Summary>('/api/summary'),
  cells: () => request<CellStatus[]>('/api/cells'),
  cell: (id: number) => request<CellDetail>(`/api/cells/${id}?history=180`),
  anomalies: (status: 'open' | 'all' = 'open') => request<Anomaly[]>(`/api/anomalies?status=${status}&limit=40`),
  ask: (question: string, history: ChatTurn[], cellId?: number) =>
    request<AskResponse>('/api/assistant', {
      method: 'POST',
      body: JSON.stringify({ question, history, cell_id: cellId }),
    }),
  injectFault: (cellId: number, kind: FaultKind) =>
    request<unknown>('/api/sim/faults', {
      method: 'POST',
      body: JSON.stringify({ cell_id: cellId, kind, duration_ticks: 90 }),
    }),
};
