# Runbook: site hardware or transport fault

## Symptoms

- All sectors (cells) on the same site degrade at the same time.
- DL throughput collapses far below baseline, often by more than half.
- RRC setup success falls sharply and the drop rate rises sharply.
- PRB utilisation may look normal or low, because users cannot get service and move elsewhere.

The key sign is that the problem is site-wide. Several unrelated cells degrading at once is rare,
so when every sector on a site goes bad together, suspect something they share.

## Shared components to suspect

- The baseband unit or a radio unit (hardware alarm, temperature, power).
- Transport (backhaul) links: packet loss, high latency or a link down cuts capacity for every sector.
- Power supply or battery backup at the site.
- Synchronisation (GPS/PTP) problems, which can cause interference and failed handovers.

## Checks

1. Check active alarms for the site's baseband, radio units and transport equipment.
2. Check transport KPIs: link utilisation, packet loss and latency on the backhaul.
3. Check whether neighbouring sites on the same transport ring or aggregation router are affected.
4. Check recent software upgrades or configuration changes on the site.

## Actions

- Hardware alarm: restart the affected unit if allowed by procedure, otherwise dispatch a field engineer
  with a replacement part.
- Transport problem: hand over to the transport operations team with the affected site list.
- While the site is degraded, expect traffic to move to neighbouring cells. Watch them for congestion.
