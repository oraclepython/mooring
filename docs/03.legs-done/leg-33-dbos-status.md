# Leg 33: DBOS status view (N18)

- **Delivered:** `GET /v1/engine` and a panel on Operations > Activity say what DBOS has open and what is left over, compared with Mooring's own operations. One check two minutes after a start raises a notification if there is something. Read-only
- **State:** merged and deployed on ns10: ✅ done 2026-12-25 (PR #275, ns10 b9cad95; no migration, `compose.yml` unchanged); notes [`leg-33-dbos-status.md`](../design/leg-33-dbos-status.md) · plan [`leg-33-dbos-status.md`](../plans/leg-33-dbos-status.md)
- **Backlog:** ~~B-208~~; new: [B-210](../01.legs-backlog/B-210-leg-33-review-minors.md), [B-211](../01.legs-backlog/B-211-faster-api-tests.md)

Dan, 2026-12-25: "Let's worry about presenting a status on DBOS once the current implementation is completed with all of its tasks."; then, on the plan, "looks, proceed".
