# B-122: Ranges panel: overlapping loads and a thrown Stage

- **Status:** done 2026-12-21 (overlapping loads in leg-15b3; thrown Stage in leg 22a, PR #127)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-14b fix-wave re-review

Two overlapping `load()` calls have no stale guard (the later answer may lose to the earlier); a network error thrown inside a row's Stage is an unhandled rejection (no message on the row).
