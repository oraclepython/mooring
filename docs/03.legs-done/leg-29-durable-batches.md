# Leg 29: Atomic records, and batches on DBOS (N17, slices A and B)

- **Delivered:** Mooring stopping at a bad moment no longer loses a history entry, a notification or its own staged deletion; a batch is one durable operation on DBOS, with its tables in `mooring.db`, and sending it again after a lost answer never applies it twice
- **State:** merged and deployed on ns10: ✅ done 2026-12-25 (29a PR #256, ns10 ef1954e; 29b PR #258, ns10 649d75a; migrations 0022 and 0023, so a rollback restores the data backup; `compose.yml` unchanged); notes [`leg-29-durable-batches.md`](../design/leg-29-durable-batches.md) · plan [`leg-29-durable-batches.md`](../plans/leg-29-durable-batches.md)
- **Backlog:** [B-203](../01.legs-backlog/B-203-durable-operations.md) stays open for the later slices; new: [B-204](../01.legs-backlog/B-204-leg-29a-review-minors.md), [B-205](../01.legs-backlog/B-205-leg-29b-review-minors.md)

Dan, 2026-12-24: "Looks good, proceed."
