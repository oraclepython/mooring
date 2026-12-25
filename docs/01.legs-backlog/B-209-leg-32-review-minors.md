# B-209: Leg 32 minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 32, its review and tests, 2026-12-25

Known. None replaces the live file or restarts dhcpd.

1. A dhcpd that Docker itself restarted (its restart count went up) may not count as having loaded the file, so an open question would not close by itself; a person answers it. Suspected from the code, not reproduced.
2. An open deployment and no helper configured: changes are refused (409 `deployment_running`) and no question is asked until the helper is configured. The start logs a warning.
3. `TestLineDiffFast` has a limit of 1 s and can fail under the race detector on a busy computer; it passes alone.
