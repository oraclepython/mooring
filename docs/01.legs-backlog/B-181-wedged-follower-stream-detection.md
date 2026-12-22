# B-181: Wedged follower/stream detection

- **Status:** open
- **Area:** Deploy and ops
- **Timeline group:** N9
- **Source:** leg-20 plan review (2026-12-18)

Leg 20 marks the helper stuck only when Docker or the dhcpd container cannot be inspected for 2 minutes (B-135, partly). A hung log/events stream or a deadlocked follower while inspect still works stays "healthy". Needs a progress signal without a timer (Dan's no-polling rule).
