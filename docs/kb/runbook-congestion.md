# Runbook: cell congestion

## Symptoms

- PRB utilisation above 85-90% for several consecutive periods.
- DL user throughput well below the cell's baseline.
- At higher load, RRC setup success starts to fall and the drop rate rises slightly, because
  admission control rejects new users and overloaded users lose their connection.

## Checks

1. Confirm the load is sustained and not a one-off spike. Look at the last 10-20 samples.
2. Compare with the daily pattern. If the cell is simply at its busy hour and still within its
   normal range, it is expected load, not a fault.
3. Check the other sectors on the same site and the neighbouring cells. If a neighbour is down
   or degraded, traffic may have moved onto this cell.
4. Check for a local event (concert, match, conference) or a recent parameter change.

## Actions

- Short term: enable or tune load balancing so traffic moves to less loaded neighbours or other carriers
  (for example, mobility load balancing or adjusting cell individual offsets).
- If a neighbour outage caused it, fix the neighbour first; the congestion usually clears by itself.
- Long term, if the cell is congested every busy hour: plan more capacity, such as a new carrier,
  more bandwidth, a sector split or a small cell.

## When to escalate

Escalate to the optimisation team if congestion lasts more than one busy hour on consecutive days,
or if the drop rate goes above 1% because of the load.
