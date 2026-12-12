# Legs index

One page to answer "what's next?". The top part lists candidate legs:
groups of open backlog items, ready to turn into leg notes and a plan once
Dan picks one. The bottom part lists finished legs, one line each.
**The leg notes stay the source of truth.** Their own `Status:` lines were
written while each leg was being built and are often out of date; this page
gives the final state. Decisions are in [`decisions-index.md`](decisions-index.md)
and open items in [`../backlog.md`](../backlog.md).

Last swept 2026-12-11: main 5261578, code f9aee6b, the same code as on ns10.

## Next: candidate legs (not approved; Dan chooses)

Ordered by Claude's recommendation. Each one needs leg notes, a plan and
Dan's approval before work starts ([legs need approval](#how-a-leg-runs)).

| # | Candidate | Backlog | Why / size |
| --- | --- | --- | --- |
| N1 | **Event pipeline reliability** | B-139, B-137, B-135, B-140/B-154, B-141 | B-139 can skip events with no gap reported (breaks the silent-failure rule): add a spool epoch to the events protocol and cursor. Self-healing spool/cursor, helper health beyond sockets, fix the load-dependent flaky tests (gates currently run one at a time). Medium. |
| N2 | **Retire the pair-era ns10 checks** | B-103, B-073 | Dan said yes 2026-12-05. `ns10-pair`, `ns10-twin-alone`, `ns10-dns` cause most of the 25 warnings that come back on every write. Small, its own branch. |
| N3 | **No-polling review of `mooring-leases`** | B-111 | Still polls (5 min safety net plus helper status). Move it to events from the 15b generator, keep a configurable poll only as a safety net. Small to medium. |
| N4 | **Lifecycle and DNS follow-ups** | B-162, B-159, B-160, B-161, B-153, B-157 | A settings save with no changes still logs as a change (seen on ns10); outage table growth; 15d/15e residuals and minors. Should land before the first auto-deletion, around 2026-12-27. Medium. |
| N5 | **Event and history edges** | B-142, B-143, B-144, B-145, B-146, B-147, B-148, B-149, B-150, B-151, B-132, B-133, B-134, B-136, B-138 | Leftovers from the 15b–15c reviews. Start with B-146 (MAC filter is case-sensitive), B-150 (history gaps only logged) and B-149 (restore drops comments). Medium, can be split. |
| N6 | **API refactor (structure only)** | B-095, B-106, B-115, B-118, B-119, B-120 | Move about 230 legacy tests off the name→id translation; split `internal/api/blocks.go` (about 1,900 lines); share one `listen()` helper; fix the Stage and batch order issues. No behaviour change apart from the B-118–B-120 fixes. Medium. |
| N7 | **Conf and semantics edges** | B-100, B-126, B-127, B-128, B-129, B-130, B-131, B-123 | Scope chain for shared-network pools, case-only rename, `wrong_kind` codes, a content hash for the dhcpd load check. Small items, can be done together. |
| N8 | **UI polish** | B-107, B-108, B-113, B-122, B-080–B-087, B-094, B-097 | Grid, reserve-from-lease form, the event stream that outlives its session (B-113 is a security item: do it first), CSP, static assets. Small items. |

Housekeeping, not legs:

- B-053: remove the test host `mooring-test-imaginary` from ns10 (needs Dan's go).
- B-057: write a short leg-11 (cut-over) note recording that it is done.
- B-102: put the co-author trailer and test-first order into the `mooring-brief` template.
- Delete the 3 old agent worktrees under `.claude/worktrees/` (detached HEADs).

Parked by Dan (do not start without asking): B-059 `moor` laptop client,
B-039 DHCPv6, B-049 Postgres, B-050 clustering, B-018 named tokens,
B-019 mTLS, B-020 several drafts, B-021 three-way merge, B-063 licence and
public repo, B-064 the name.

## Done

All merged into main and deployed on ns10 unless the row says otherwise.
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

## How a leg runs

Pick a candidate → leg notes `docs/design/leg-NN-*.md` and plan
`docs/plans/leg-NN-*.md` (skill `mooring-brief`) → Dan approves the plan →
topic branch, sonnet subagents, `scripts/gate.sh` green → PR → Dan says go
for the merge → deploy with skill `mooring-deploy` behind Dan's go →
`mooring-checkpoint`: move the leg from Next to Done here.
