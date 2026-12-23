# B-184: Leg 22d review minors (batch)

- **Status:** done in leg-25 (rest closed, leg-25 decision 9; PR #220)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** slice review of leg 22d (2026-12-21)

- A batch refused by one operation's own error may carry findings from that same step; they get no `step`, because the replay stops
  at the failing step. They show above the table, the error itself in its row.
- Zone form: when the queued key is removed from the batch while the form is open, the select shows the key's bare id. The API
  refuses such a zone, so only the label is wrong.
