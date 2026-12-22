# B-142: Event store edges

- **Status:** done in leg-21 (retention PR #116, 2026-12-18; the rest PR #147, 2026-12-22)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b2 reviews

`ReceivedAt` from the caller ignored; BeforeID ignored without BeforeTime; uint64 seq vs SQLite int64; no guard on zero event time; retention can drop the only `dhcpd-started` of a dhcpd running > 90 days (then `loaded_at` empty).
