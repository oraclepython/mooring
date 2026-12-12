# B-124: Restart dhcpd from the web

- **Status:** done in leg-15b3
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** #37; leg-14b §7.6

#37 reports `stale`/`not_running` but the restart stays a hand step; a hand `docker restart` sends no `dhcpd` event. Dan (2026-12-06): yes, plan it — a restart button (helper restart op, audited, behind a confirm) for a later leg.
