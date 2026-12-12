# B-158: Technitium settings for Mooring

- **Status:** done (2026-12-11, Dan)
- **Area:** ns10
- **Timeline group:** —
- **Source:** session 2026-12-11

Per zone: `mooring-key` allowed; Dynamic Updates from `172.20.0.0/16` (the API container's bridge network, 172.20.0.2); security policy `mooring-key` for `<zone>` **and** `*.<zone>`; zone transfer for the same address and key. If the compose network changes, the address changes with it. README §8c.
