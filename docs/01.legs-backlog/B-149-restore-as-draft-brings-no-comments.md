# B-149: Restore-as-draft brings no comments back

- **Status:** done in leg-21
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15c T4b

Reservation writes refuse `comments` (read_only), so a restored host loses its comments and a comments-only change restores nothing (15c R13). Route comments through the restore (via `/v1/comments` steps) or say so in the answer.
