# Leg 32: deployments and restores on DBOS — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** done 2026-12-25 (PR #271, ns10 d742006); results in the [notes §3](../design/leg-32-deployments.md#3-results-2026-12-25).

**Goal:** a deployment or restore that a stop interrupts is brought to a true end instead of only being marked `interrupted`.

**Spec:** design [§5](../design/2026-12-24-durable-operations-design.md#5-deployments-and-restores); the rulings in the [notes](../design/leg-32-deployments.md) win where they differ. Briefs and ledger: `.superpowers/sdd/leg-32-deployments/`.

Branch `leg/32-deployments`, one PR, one ns10 upgrade.

| # | Task | Contents | Tests |
| --- | --- | --- | --- |
| 1 | `internal/deploy` | the two marks as a hook that can refuse; `Probe` (live file old, new or neither; loaded or not); `PutBack` from a backup with its hash checked. `Install`'s steps, order and checks unchanged | today's tests unchanged; the mark refused; stopped after each step, then probed; a damaged or missing backup |
| 2 | `internal/store`, `internal/durable` | row and operation created together; base, row, history and operation ended together; workflow `deployment` | each transaction fails as a whole; killed at each step; the other three workflows unchanged |
| 3 | `internal/draft` | deployments and restores through the workflow; the record step shared by the first run and a finish; writes refused while a question is open | today's deploy and restore tests unchanged; record-only; a panic; automatic deletion's cause and reasons kept |
| 4 | `internal/api`, `cmd/mooring-api` | recovery at the start by the table, waiting for dhcpd's event, answers, notification, closing by itself, change sets, stored console steps, stop order, clean-up, OpenAPI | each row of the table for a deployment and a restore; each answer and each 409; no restart and no file change by a start; a change set asks once |
| 5 | `web` | the page of a deployment operation with its answers, band, console after a restart | component tests; browser test |
| 6 | Whole | review of the branch; e2e against a real dhcpd with the API killed before the rename, between rename and restart, while waiting for dhcpd, and during the put-back; all e2e; `deploy/README.md`; PR, merge, ns10 upgrade, records | upgrade test b4afd30 → new, and the old version on the new data |

Task 1 and 2 run at the same time, then 3, 4 and 5 one after the other. The controller reads the full diff of tasks 1 to 4: this is the only code that replaces `dhcpd.conf` and restarts dhcpd.

**Deploy:** no migration, `compose.yml` unchanged, data backup as always. The upgrade does not restart dhcpd. No deployment is run on ns10 as a test; Dan's next one is the first real use.
