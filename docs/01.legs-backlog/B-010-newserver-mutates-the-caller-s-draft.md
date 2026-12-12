# B-010: `NewServer` mutates the caller's `*draft.Pipeline`

- **Status:** dropped (leg 12: intended, documented)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-06b §6

It sets `CommentPlaces`; the comment id is filled before the pipeline check and discarded on refusal.
