# Runbook: uplink interference

## Symptoms

- RRC setup success rate falls (the cell cannot decode connection requests from devices).
- Call drop rate rises.
- DL throughput falls moderately because of retransmissions and poorer link adaptation.
- PRB utilisation is usually normal: the cell is not busy, it is struggling to hear devices.
- Usually affects a single cell or sector rather than the whole site.

## Checks

1. Check the uplink noise and interference level (received interference power per PRB) if available.
   A raised noise floor across all PRBs suggests external interference. A rise on specific PRBs
   suggests a narrowband interferer.
2. Check whether the problem follows a time pattern (business hours, nights), which often points
   to a specific external source such as faulty equipment or an illegal repeater.
3. Check recent changes on this cell and its neighbours: antenna tilt, power or frequency changes
   can create interference between your own cells.
4. Check the other sectors on the site. If all three sectors degrade at once, it is more likely a
   site-level hardware or transport fault (see the hardware runbook).

## Actions

- Internal interference: revert recent parameter changes, review tilt and power on the neighbours.
- External interference: raise a ticket for a field team with a spectrum analyser to locate the source,
  and report it to the regulator if it is an illegal transmitter.
- As mitigation, interference-aware scheduling or moving traffic to another carrier can reduce the impact.
