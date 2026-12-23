# B-077: Expired sessions are never pruned

- **Status:** done in leg-25 (PR #219)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-10a review M3

A session that expires and is never presented again stays as a row (tiny; token delete cascades). Prune with the audit retention job.
