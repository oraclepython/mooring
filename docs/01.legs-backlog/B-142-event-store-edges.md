# B-142: Event store edges

- **Status:** open
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b2 reviews

`ReceivedAt` from the caller ignored; BeforeID ignored without BeforeTime; uint64 seq vs SQLite int64; no guard on zero event time; retention can drop the only `dhcpd-started` of a dhcpd running > 90 days (then `loaded_at` empty).
