# HK leg 27: check the first removals on ns10

- **State:** open; due from 2026-12-30
- **Notes:** [leg 27](../design/leg-27-deployment-retention.md)

Read-only. With the 142 deployments of 2026-12-24 and the default rules, 1 is due from 2026-12-30T04:44:34Z, 35 by 2027-01-03, 131 by 2027-01-23. The clean-up runs at a start, every
24 hours, and after a deployment or restore, so a removal can come up to a day later. Compare the `deployment removed by retention` log lines with that, see that both backup folders lost
exactly those files, no `deployment-retention-*` notification, the preserved copy intact.

2026-12-25: overtaken in part. Dan set `deployment_days` to 10; the save (before #277) removed 122 deployments at 22:18:01Z, and the start of e994a19 removed the 6 due since.
Still to check: both backup folders lost exactly those files. The preserved copy of leg 27 is no longer on ns10 (its folder last changed 2026-12-24 21:25Z, before any removal).
