# Runbook: high call drop rate

## Symptoms

- Call drop rate above 1% (healthy is below 0.5%), sustained for several periods.

## Common causes and how to tell them apart

| Cause | Typical signs |
|---|---|
| Uplink interference | RRC setup success also falls; one cell affected |
| Congestion | PRB utilisation above 90%; throughput down |
| Hardware or transport fault | Every sector on the site affected at once; throughput collapses |
| Coverage hole at cell edge | Drops rise slowly over days; often linked to a tilt or power change |
| Handover failures | Drops cluster at borders with specific neighbours; often after neighbour-list changes |

## Checks

1. Look at the cell's other KPIs at the same time to pick the most likely cause from the table above.
2. Check the other sectors on the same site.
3. Check for recent changes (software, parameters, neighbour relations).
4. If available, check handover success rates towards each neighbour.

## Actions

- Follow the runbook for the cause you identified (interference, congestion or hardware/transport).
- For handover problems: review neighbour relations and handover thresholds for the affected border.
- For coverage holes: review antenna tilt and power, or plan a coverage improvement.
