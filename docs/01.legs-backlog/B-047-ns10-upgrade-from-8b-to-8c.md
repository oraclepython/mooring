# B-047: ns10 upgrade from 8b to 8c

- **Status:** done (2026-12-01)
- **Area:** Deploy and ops
- **Timeline group:** —
- **Source:** session 2026-12-01; leg-08c §5

Done 2026-12-01 with Dan's go at each step, straight to main c1eb1ae (8c + 7a + 7b), per `deploy/README.md` §10: migration 0005, backup `data.bak-954b703`, validate ok, drift false, `rendered_equal` true; 8b images removed. API token rotated the same day.
