# Leg 27: Deployments pages, preserved copies, retention (N15)

- **Delivered:** the Deployments list in pages; a preserved copy of the current deployment (database, `dhcpd.conf`, leases, checksums) outside every rule, with a restore; deployments older than 30 days removed with both backups (the current one and 10 before it stay), everything after 6 months; Clean up now
- **State:** merged and deployed on ns10: ✅ done 2026-12-24 (PRs #232, #233, #238; ns10 249f19e; migrations 0020 and 0021, `compose.yml` unchanged); notes [`leg-27-deployment-retention.md`](../design/leg-27-deployment-retention.md) · plan [`leg-27-deployment-retention.md`](../plans/leg-27-deployment-retention.md)
- **Backlog:** ~~[B-198](../01.legs-backlog/B-198-deployment-pages-and-retention.md)~~; new: [B-199](../01.legs-backlog/B-199-leg-27-review-minors.md), [B-200](../01.legs-backlog/B-200-clean-up-with-a-clock-far-ahead.md)

Dan, 2026-12-24: "yes, go ahead" (plan, merges and deployments).
