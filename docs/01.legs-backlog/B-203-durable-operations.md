# B-203: Durable operations: lifecycle, deployments, batches

- **Status:** open
- **Area:** API
- **Timeline group:** N17
- **Source:** Dan, 2026-12-24 (question about DBOS)

Work with several steps should survive a crash: finish, stop safely or ask Dan, and never leave a gap in silence. Design: [`2026-12-24-durable-operations-design.md`](../design/2026-12-24-durable-operations-design.md).

Dan, 2026-12-24: implement it with DBOS, its tables in `mooring.db`, for batches, DNS and the rest of the proposals. The planned DHCP server in Go is a larger, later plan and not part of this. Five slices (§10 of the design); each still needs a plan that Dan approves. Of the nine gaps, G1, G2, G3 and G6 were reproduced and closed in leg 29a (2026-12-25); the others come from reading the code. G7 was closed in leg 29b (2026-12-25, PR #258): batches run on DBOS. Left: slices C (stale and active again, with DNS), D (deployments and restores; G4, G5, G9) and E (change sets; G8).
