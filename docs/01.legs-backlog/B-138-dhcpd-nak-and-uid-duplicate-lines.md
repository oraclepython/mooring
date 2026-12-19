# B-138: dhcpd NAK and uid-duplicate lines as events

- **Status:** dropped
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b1 reviews

`DHCPNAK` and `uid lease … is duplicate` (frequent on ns10) are not events (ruling 15b-9). Add if wanted.

Dropped 2026-12-18 (Dan): "no NAK events, close B-138" — DHCPNAK and uid-duplicate lines stay out of the events.
