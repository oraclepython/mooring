# B-206: Leg 30 minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 30 and issue #261, 2026-12-25

Known and harmless today.

1. A tracked host that stops being stale because the threshold was raised or stale marking was turned off gets a history text that is not true: "untracked" when it was never seen, "seen again" when it was seen long ago. Its DNS records are restored correctly.
2. When a host's DNS zones cannot be computed at the mark, a full sweep is queued and the text speaks of DNS records even if the host has none.
3. Every ended DNS job wakes all waiting operations, two reads each. Not measured; no matter with ns10's number of hosts.
4. If the clock steps back between a stale mark and the host being tracked anew, the history says "untracked" and there is no notification. The DNS records are restored.
