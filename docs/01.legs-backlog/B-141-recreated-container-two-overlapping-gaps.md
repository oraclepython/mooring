# B-141: Recreated container: two overlapping gaps

- **Status:** done in leg-20 (PR #110, 2026-12-18)
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-15b2 reviews

With no Docker start replayed, the follower adds a `docker-events` gap beside `container-recreated` for the same period (over-report).
