# B-181: Wedged follower/stream detection

- **Status:** done in leg-26 (PR #228, 2026-12-24)
- **Area:** Deploy and ops
- **Timeline group:** N13
- **Source:** leg-20 plan review (2026-12-18)

Leg 20 marks the helper stuck only when Docker or the dhcpd container cannot be inspected for 2 minutes (B-135, partly). A hung log/events stream or a deadlocked follower while inspect still works stays "healthy". Needs a progress signal without a timer (Dan's no-polling rule).

Moved from N9 to its own group on 2026-12-23 (Dan): it needs a design first, not a small fix.
