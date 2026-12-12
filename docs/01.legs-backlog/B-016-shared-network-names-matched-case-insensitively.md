# B-016: Shared-network names matched case-insensitively

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg-07a §6, §7.5

Stricter than dhcpd (which accepts `a` beside `A`, even identical names). An imported file with such a pair imports; the networks are reachable only as `ambiguous` (409) until fixed. Kept and documented in 7a.
