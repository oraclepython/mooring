# B-160: Outage table can grow

- **Status:** done in leg-18a
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** leg-15e fix-wave re-review

Outages are pruned only past min(retention, oldest host since), so a long-unseen tracked host keeps every outage. Compact merged outages or cap them.
