# Leg 32: Deployments and restores on DBOS (N17, slice D)

- **Delivered:** a deployment or restore that a stop of Mooring interrupts is brought to a true end: Mooring looks at the live file and at dhcpd and records what it finds, or asks (finish, put the old file back, acknowledge). It never replaces the file or restarts dhcpd because it came back up. While a question is open, changes and DNS jobs wait; it closes by itself once dhcpd has loaded the file. With this leg N17 is complete
- **State:** merged and deployed on ns10: ✅ done 2026-12-25 (PR #271, ns10 d742006; no migration, `compose.yml` unchanged); notes [`leg-32-deployments.md`](../design/leg-32-deployments.md) · plan [`leg-32-deployments.md`](../plans/leg-32-deployments.md)
- **Backlog:** ~~B-203~~; new: [B-208](../01.legs-backlog/B-208-dbos-status-view.md), [B-209](../01.legs-backlog/B-209-leg-32-review-minors.md)

Dan, 2026-12-25: "migrate deployment and restores to DBOS"; "approved, build it, open pr, merge and deploy".
