# Legs done

**Work that is done: merged into `main` and deployed to ns10** (Dan,
2026-12-12). One line per leg or finished item, newest at the bottom.
Items move here from [`legs-index.md`](legs-index.md) at the checkpoint
after they are done; the plan of record for work not yet started is the
[backlog timeline](../backlog.md#timeline).

- Merged but not yet deployed is **not** done: it stays under "Now" in the
  legs index until it runs on ns10.
- Work that never ships to ns10 (docs, skills, process, laptop tooling) is
  done when merged; it goes under "Other finished items".
- New rows name the PR and the code version that went to ns10.
- **The leg notes stay the source of truth**; their own `Status:` lines
  were written while each leg was being built and are often out of date,
  so this page gives the final state.

Last swept 2026-12-11: main 7cdcedb, code f9aee6b, the same code as on ns10.

## Legs

Every row is merged into main and deployed on ns10.
Notes are in `docs/design/`, plans in `docs/plans/`; the files share the
leg's name.

| Leg | What it delivered | Notes · plan |
| --- | --- | --- |
| 1 | Lexer, concrete syntax tree, printer that reproduces the file byte for byte | [notes](leg-01-lexer-cst.md) · [plan](../plans/leg-01-lexer-cst.md) |
| 2 | Statement catalogue, where each statement may appear, argument grammar | [notes](leg-02-catalogue-statements.md) · [plan](../plans/leg-02-catalogue-statements.md) |
| 3 | Option catalogue, option values, custom option definitions | [notes](leg-03-catalogue-options.md) · [plan](../plans/leg-03-catalogue-options.md) |
| 4 | Expressions, conditional and event blocks | [notes](leg-04-expressions.md) · [plan](../plans/leg-04-expressions.md) |
| 5a | Typed region model, import, renderer with self-check, semantic diff | [notes](leg-05a-model-render.md) · [plan](../plans/leg-05a-model-render.md) |
| 5b | Semantic analysis (L3 checks) | [notes](leg-05b-semantics.md) · [plan](../plans/leg-05b-semantics.md) |
| 6a | Store (SQLite/ent), API core, draft, batches | [notes](leg-06a-store-api-core.md) · [plan](../plans/leg-06a-store-api-core.md) |
| 6b | The other core regions (subnets, pools, hosts, keys, zones…) | [notes](leg-06b-api-core-regions.md) · [plan](../plans/leg-06b-api-core-regions.md) |
| 7a | Shared networks, groups, classes, failover peers | [notes](leg-07a-api-regions.md) · [plan](../plans/leg-07a-api-regions.md) |
| 7b | Conditionals, events, functions, expression trees | [notes](leg-07b-api-blocks.md) · [plan](../plans/leg-07b-api-blocks.md) |
| 8a | API container running beside isc-dhcpd | [notes](leg-08a-api-container.md) · [plan](../plans/leg-08a-api-container.md) |
| 8b | Restart helper, deployments, drift check | [notes](leg-08b-helper-deploy.md) · [plan](../plans/leg-08b-helper-deploy.md) |
| 8c | Reconcile, DDNS feedback, audit retention | [notes](leg-08c-reconcile-ddns.md) · [plan](../plans/leg-08c-reconcile-ddns.md) |
| 9a | Site profile mechanism, ns10 ranges and checks | [notes](leg-09a-profile-checks.md) · [plan](../plans/leg-09a-profile-checks.md) |
| 9b | Leases mirror, free-address grid (reservation pairs dropped) | [notes](leg-9b-leases-grid.md) · [plan](../plans/leg-9b-leases-grid.md) |
| 10a | Backend for the web front end (sessions, static serving) | [notes](leg-10a-frontend-backend.md) · [plan](../plans/leg-10a-frontend-backend.md) |
| 10b | Front-end shell, draft and deploy flow, global settings | [notes](leg-10b-frontend-shell.md) · [plan](../plans/leg-10b-frontend-shell.md) |
| 10c | Core region pages, batch page | [notes](leg-10c-frontend-regions.md) · [plan](../plans/leg-10c-frontend-regions.md) |
| 11 | Cut-over from dhcpres: import and first deployment 2026-11-29/30. Done in practice; no note yet (B-057) | — |
| 12 | API cleanup (parked minors B-002–B-016, B-065, B-067) | [notes](leg-12-api-cleanup.md) · [plan](../plans/leg-12-api-cleanup.md) |
| 13a | Entity ids in the model and in the file (`# mooring-id:` markers) | [notes](leg-13a-entity-ids-model.md) · [plan](../plans/leg-13a-entity-ids-model.md) |
| 13b | API and web address everything by id; rename cascade. 13c (first deployment that wrote the markers) done by Dan 2026-12-04 | [notes](leg-13b-entity-ids-api.md) · [plan](../plans/leg-13b-entity-ids-api.md) |
| 14a | Drift watch, SSE `/v1/events`, drift-aware writes, reconcile rebase | [notes](leg-14a-drift-watch.md) · [plan](../plans/leg-14a-drift-watch.md) |
| 14b | Subnet ranges panel, Stage check | [notes](leg-14b-ranges-panel.md) · [plan](../plans/leg-14b-ranges-panel.md) |
| 15a | Config prep: `deny client-updates`, `dyn-` names, required `ddns-hostname` | [notes](leg-15a-config-prep.md) · [plan](../plans/leg-15a-config-prep.md) |
| 15b | Event generator: 15b-1 helper events, 15b-2 API events and gate, 15b-3 web events and restart button | [notes](leg-15b-event-generator.md) · plans [b1](../plans/leg-15b1-helper-events.md), [b2](../plans/leg-15b2-api-events.md), [b3](../plans/leg-15b3-web-events.md) |
| 15c | Change history, search, restore as draft | [notes](leg-15c-change-history.md) · [plan](../plans/leg-15c-change-history.md) |
| 15d | DNS reconciliation (AXFR probe, conditional writes, repair table) | [notes](leg-15d-dns-reconciliation.md) · [plan](../plans/leg-15d-dns-reconciliation.md) |
| 15e | Watches, last seen, stale and delete lifecycle, lifecycle settings and web section. Deployed 2026-12-12; delete turned on by Dan | [notes](leg-15e-watches-lifecycle.md) · [plan](../plans/leg-15e-watches-lifecycle.md) |
| fix | `= expression` on server parameters: parked 2026-11-21, done in 15a (B-033) | [notes](fix-param-expressions.md) · [plan](../plans/fix-param-expressions.md) |

## Other finished items

Candidates and housekeeping points from `legs-index.md` that were finished
outside a numbered leg go here: `| Item | What was done | Date · PR/commit |`.

| Item | What was done | Date · PR/commit |
| --- | --- | --- |
| Legs index | `legs-index.md` (what's next) and this page created | 2026-12-11 · PR #60 |
| Legs index rule | `legs-done.md` split out; rule to track next work in the index (CLAUDE.md, checkpoint 4b) | 2026-12-11 · PR #61 |
| Docs auto-merge | Docs-only PRs are opened and merged without asking (CLAUDE.md, checkpoint step 5) | 2026-12-11 · this PR |
