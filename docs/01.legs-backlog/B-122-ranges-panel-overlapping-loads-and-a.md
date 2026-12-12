# B-122: Ranges panel: overlapping loads and a thrown Stage

- **Status:** open (overlapping loads done in leg-15b3; thrown Stage open)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-14b fix-wave re-review

Two overlapping `load()` calls have no stale guard (the later answer may lose to the earlier); a network error thrown inside a row's Stage is an unhandled rejection (no message on the row).
