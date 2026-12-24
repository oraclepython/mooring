# B-199: Leg 27 review minors

- **Status:** parked
- **Area:** Deploy and ops
- **Timeline group:** Parked minors
- **Source:** leg 27, reviews of 27b and 27c, 2026-12-24

- The end of a clean-up or of a preserved copy right after a reconcile can record the drift as put back by an edit (`resolved_by`); the label only.
- A list read while a preserved copy is deleted can show it as not intact for a moment; each list hashes every copy it shows.
- The cleanup after a failed fsync of the preserved copies' folder has no test.
- `deployment-retention-failed` has two keys (the ids, the whole pass); when the two failures alternate, each can notify more than once a day.
- With an empty change history, the clean-up at the first start can remove a deployment before the backfill reads it (ns10 has its history).
