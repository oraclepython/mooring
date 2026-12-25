# Leg 30: DNS records of stale hosts on DBOS (N17, slice C)

- **Delivered:** when a host goes stale or becomes active again, Mooring follows the DNS work to its end, across restarts and long DNS outages, and records what really happened; records that are left raise a warning. With the fix of issue #261: tracking a stale host anew restores its DNS records at once
- **State:** merged and deployed on ns10: ✅ done 2026-12-25 (PR #262, fix PR #263, ns10 bf7edd8; migration 0024, so a rollback restores the data backup; `compose.yml` unchanged); notes [`leg-30-dns-records.md`](../design/leg-30-dns-records.md) · plan [`leg-30-dns-records.md`](../plans/leg-30-dns-records.md)
- **Backlog:** [B-203](../01.legs-backlog/B-203-durable-operations.md) stays open for the later slices; new: [B-206](../01.legs-backlog/B-206-leg-30-review-minors.md)

Dan, 2026-12-25: "move dns records to dbos, then change sets onto DBOS (N17). Autoapprove plans, open prs, merge and deploy."
