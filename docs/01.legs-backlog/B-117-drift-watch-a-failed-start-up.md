# B-117: Drift watch: a failed start-up check is not retried

- **Status:** done in leg-14b
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** leg-14a re-review N1

The first check runs in `OnStart` after `last` is captured; if it fails (e.g. SQLite busy at boot) the poll sees no change, so a hand edit made while Mooring was down stays unshown until the file changes or a deploy ends. Retry the start-up check on the next poll tick (same mechanism as I1). Deploy still refuses on its own drift check.
