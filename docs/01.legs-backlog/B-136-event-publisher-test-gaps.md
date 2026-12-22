# B-136: Event publisher test gaps

- **Status:** done in leg-21d (PR #150, 2026-12-22)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b1 reviews

No e2e for "publisher dies, helper turns unhealthy" (run the image read-only without a state volume); no test that the events server stays silent on connect-and-close; no test for the first-run baseline race fix; `events` summary line's idle wording (trivial).
