# How RAN Insight detects anomalies

## Baselines

Every cell has its own baseline for every KPI. Cells differ a lot (a busy city-centre cell and a
rural cell have very different normal values), so comparing each cell with itself works better than
fixed thresholds.

The baseline is an exponentially weighted moving average (EWMA) of the KPI, together with an
exponentially weighted variance. New samples have the most weight, so the baseline slowly follows
the daily traffic pattern. Each baseline needs 30 samples of warm-up before scoring starts.

## Scoring

For each new sample, the detector computes a score: how many standard deviations the value sits from
the baseline, in the direction that is bad for that KPI. A rise is bad for PRB utilisation and drop rate.
A fall is bad for RRC setup success and throughput. Improvements are never flagged.

Each KPI has a minimum standard deviation, so a very stable cell does not raise alarms for tiny changes.

## Opening and clearing

- An anomaly opens after 3 consecutive samples with a score of 3 or more. Single spikes are ignored.
- While an anomaly is open, the baseline is frozen, so the fault does not become the new normal.
- The anomaly clears after 5 consecutive samples with a score below 1.5.

## Severity

| Severity | Peak score |
|---|---|
| Minor | 3 to 5 standard deviations |
| Major | 5 to 8 standard deviations |
| Critical | 8 or more standard deviations |

Severity can escalate while an anomaly is open, but never goes down; it records the worst point.

## Limits

- Slow drifts over many hours are absorbed into the baseline and will not be flagged.
- After a restart of the ingest service, baselines are re-learned during warm-up.
- A cell is judged against its own history, so a cell that has always performed badly will not be flagged.
  Use the ranking of worst cells for that.
