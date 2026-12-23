# B-192: Leg 24 review minors

- **Status:** done in leg-25 (rest closed, leg-25 decision 9; PR #220)
- **Area:** API
- **Timeline group:** N9
- **Source:** leg 24 review, 2026-12-22

- Restoring a rename from the history lets the DNS name follow again: host `x` with the DNS name `Y`, renamed `y`, then restored, has `x`,
  not `Y`.
- A file written after dhcpd read its config but before "Server starting service." is hashed as the loaded one. The state already said
  `loaded` there; now a later chmod no longer turns it `stale`.
- Each `dhcpd-started` event waits for one helper status call (at most 3 s, by reading) before the next event is handled.
- No test for the file changing while `NoteLoadedFile` reads it, nor for its call at API start (seen working on ns10).
