# B-123: dhcpd load check: false `stale` and a missed edit

- **Status:** done in leg-24 (PR #177, 2026-12-22)
- **Area:** Client and UI
- **Timeline group:** N7
- **Source:** #37; leg-14b §6

An identical rewrite or a chmod of the live file reads `stale` (ctime moves, content does not); a hand edit within 10 s of a dhcpd start is not flagged (grace for the entrypoint's `chown -R /config`). A content hash taken at dhcpd start would close both.
