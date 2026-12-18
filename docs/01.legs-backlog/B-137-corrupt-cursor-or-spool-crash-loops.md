# B-137: Corrupt cursor or spool crash-loops the publisher

- **Status:** done in leg-20 (PR #110, 2026-12-18)
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-15b1 reviews

`publish-events` exits on every start, restarted every 60 s (logged, unhealthy), never self-heals. Manual recovery is in README §11; consider an automatic reset with a `spool-reset`/`no-cursor` gap.
