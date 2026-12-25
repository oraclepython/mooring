# N17: Durable operations: DNS records, deployments and change sets on DBOS

- **State:** candidate: only slice D (deployments and restores) is left, and needs Dan's word; slices A and B ([leg 29](../03.legs-done/leg-29-durable-batches.md)), C ([leg 30](../03.legs-done/leg-30-dns-records.md)) and E ([leg 31](../03.legs-done/leg-31-change-sets.md)) are done
- **Backlog:** B-203
- **Notes:** [design](../design/2026-12-24-durable-operations-design.md), §5 and §10

Slice D: a deployment or restore that a stop interrupts is finished or undone by Mooring instead of only being marked `interrupted`.
