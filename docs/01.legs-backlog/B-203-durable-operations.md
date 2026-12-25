# B-203: Durable operations: lifecycle, deployments, batches

- **Status:** open
- **Area:** API
- **Timeline group:** N17
- **Source:** Dan, 2026-12-24 (question about DBOS)

Work with several steps should survive a crash: finish, stop safely or ask Dan, and never leave a gap in silence. Design, proposed and not approved: [`2026-12-24-durable-operations-design.md`](../design/2026-12-24-durable-operations-design.md).

It lists nine gaps found by reading the code (none reproduced yet), compares DBOS with a journal of Mooring's own after a test of DBOS on our SQLite file, and proposes five slices. The engine is open (Dan, 2026-12-24): DBOS brings almost nothing to Mooring in its current state, but could bring more to the planned DHCP server written in Go, part of Mooring. The questions in its §9 are open; slice A needs none of them.
