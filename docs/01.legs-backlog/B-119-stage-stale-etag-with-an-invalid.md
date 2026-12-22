# B-119: Stage: stale ETag with an invalid batch answers 422, not 412

- **Status:** done in leg-23a (PR #155, issue #152, 2026-12-22)
- **Area:** Client and UI
- **Timeline group:** N6
- **Source:** leg-14b final review M3

`handleStage` plans the batch before comparing If-Match with the head, so a stale tab with a bad step sees the step's refusal instead of "reload". Compare the ETag first.
