# Leg 31: Change sets on DBOS (N17, slice E)

- **Delivered:** "Stage and deploy": a batch is staged, deployed and its DNS records followed as one operation, which survives a stop of Mooring. Mooring never deploys because it came back up: it asks. Operations > Activity lists batches, DNS record work and change sets. With the fix of issue #266: a stop waits for a deployment that runs in the background
- **State:** merged and deployed on ns10: ✅ done 2026-12-25 (PR #268, fix PR #267, ns10 b4afd30; no migration, `compose.yml` unchanged); notes [`leg-31-change-sets.md`](../design/leg-31-change-sets.md) · plan [`leg-31-change-sets.md`](../plans/leg-31-change-sets.md)
- **Backlog:** [B-203](../01.legs-backlog/B-203-durable-operations.md) stays open for slice D; new: [B-207](../01.legs-backlog/B-207-leg-31-review-minors.md)

Dan, 2026-12-25: "move dns records to dbos, then change sets onto DBOS (N17). Autoapprove plans, open prs, merge and deploy."
