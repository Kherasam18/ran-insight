import { memo } from 'react';
import type { CellStatus } from '../types';
import { KPI_SHORT } from '../format';

interface Props {
  cells: CellStatus[];
  selected: number | null;
  onSelect: (id: number) => void;
}

// One square per cell, coloured by its worst open anomaly.
export const CellMap = memo(function CellMap({ cells, selected, onSelect }: Props) {
  return (
    <div className="cell-map" role="list">
      {cells.map((c) => {
        const issues = c.degraded_kpis.map((k) => KPI_SHORT[k]).join(', ');
        return (
          <button
            key={c.cell_id}
            role="listitem"
            className={`cell h-${c.health} ${selected === c.cell_id ? 'cell-selected' : ''}`}
            title={`${c.name} · ${c.site}${issues ? ` · ${issues}` : ''}`}
            aria-label={`${c.name}, ${c.health === 'ok' ? 'healthy' : `${c.health}: ${issues}`}`}
            onClick={() => onSelect(c.cell_id)}
          />
        );
      })}
    </div>
  );
});
