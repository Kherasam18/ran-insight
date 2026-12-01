# KPI definitions

RAN Insight tracks four cell-level KPIs. The names follow the KPI families defined by 3GPP
(TS 32.450 for LTE and TS 28.554 for 5G), simplified for this project. Every value is reported
once per measurement period per cell.

## PRB utilisation (prb_util)

The share of downlink Physical Resource Blocks (PRBs) the scheduler used during the period, in percent.
PRBs are the unit of radio capacity, so this is the cell's load.

- Healthy range: roughly 20-75% depending on time of day.
- Above 85% for a sustained period the cell is close to congestion: new users get fewer resources,
  throughput per user falls and admission control may start rejecting connections.
- A sudden rise with no matching daily pattern usually means an event, a neighbouring cell outage
  pushing traffic onto this cell, or a parameter change.

## RRC setup success rate (rrc_success)

The percentage of RRC (Radio Resource Control) connection attempts that succeed:
successful RRC setups divided by RRC setup attempts. It is the main accessibility KPI:
it answers "can users get onto the network?"

- Healthy: above 99%.
- Below 98% needs attention, below 95% is serious.
- Typical causes of a drop: uplink interference (the cell cannot hear the device's messages),
  congestion (admission control rejects the setup), coverage problems, or hardware and transport faults.

## Call drop rate (drop_rate)

The percentage of established calls or data sessions (E-RABs in LTE, QoS flows in 5G) that end abnormally,
divided by all sessions released. It is the main retainability KPI: "once connected, do users stay connected?"

- Healthy: below 0.5%.
- Above 1% is a clear degradation, above 2% is severe.
- Typical causes: interference, coverage holes at the cell edge, failed handovers, overload, or a hardware fault.

## DL user throughput (dl_throughput)

The average downlink data rate experienced by users while they are actively receiving data, in Mbps.
It is the main integrity KPI: "how good is the service once connected?"

- Healthy values depend on the cell's bandwidth and load. Each cell is compared with its own baseline,
  not with a fixed threshold.
- Throughput falls naturally at the busy hour as more users share the cell.
- A large fall that is not explained by load points to poor radio conditions (interference, bad SINR)
  or a hardware or transport problem.

## Reading KPIs together

KPIs are most useful in combination:

| Pattern | Likely cause |
|---|---|
| PRB utilisation high, throughput down, RRC and drops mostly normal | Congestion |
| RRC success down, drop rate up, PRB utilisation normal | Uplink interference or a radio problem |
| Every KPI bad on all three sectors of one site at the same time | Site-level hardware or transport fault |
| Only one KPI moves slightly | Often noise, so check it is sustained before acting |
