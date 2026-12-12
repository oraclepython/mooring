# B-141: Recreated container: two overlapping gaps

- **Status:** open
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-15b2 reviews

With no Docker start replayed, the follower adds a `docker-events` gap beside `container-recreated` for the same period (over-report).
