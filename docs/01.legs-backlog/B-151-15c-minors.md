# B-151: 15c minors

- **Status:** done in leg-21d (PR #150, 2026-12-22); the rest in leg 21b (PR #117)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15c reviews

`q` also matches the ips JSON punctuation; no store cursor test across different times; restore's delegated body bypasses MaxBody (server-built); retention cutoff is days×24 h, not calendar days; no tests for interrupted / ErrNotAdopted / failing second DeploymentUpdate hook paths; thin backfill coverage; a backfill in progress shows an empty history without a hint; prune runs only at start.
