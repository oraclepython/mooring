# Legs done

**Work that is done: merged into `main` and deployed to ns10** (Dan,
2026-12-12). One line per leg or finished item, newest at the bottom.
Items move here from [`legs-index.md`](legs-index.md) at the checkpoint
after they are done; the plan of record for work not yet started is the
[backlog timeline](backlog.md#timeline).

- Merged but not yet deployed is **not** done: it stays under "Now" in the
  legs index until it runs on ns10.
- Work that never ships to ns10 (docs, skills, process, laptop tooling) is
  done when merged; it goes under "Other finished items".
- **Each item is its own file** in [`03.legs-done/`](03.legs-done/): legs
  as `leg-NN-<slug>.md` (what it delivered, links to its notes and plan),
  other items as `item-<date>-<slug>.md`. New files name the PR and the
  code version that went to ns10. This page is the index.
- **The leg notes stay the source of truth**; their own `Status:` lines
  were written while each leg was being built and are often out of date,
  so this page gives the final state.

Last swept 2026-12-25: ns10 5641437 = main (documents only since).

## Legs

Every row is merged into main and deployed on ns10.

| Leg | Delivered |
| --- | --- |
| [1](03.legs-done/leg-01-lexer-cst.md) | Lexer, concrete syntax tree, printer that reproduces the file byte for byte |
| [2](03.legs-done/leg-02-catalogue-statements.md) | Statement catalogue, where each statement may appear, argument grammar |
| [3](03.legs-done/leg-03-catalogue-options.md) | Option catalogue, option values, custom option definitions |
| [4](03.legs-done/leg-04-expressions.md) | Expressions, conditional and event blocks |
| [5a](03.legs-done/leg-05a-model-render.md) | Typed region model, import, renderer with self-check, semantic diff |
| [5b](03.legs-done/leg-05b-semantics.md) | Semantic analysis (L3 checks) |
| [6a](03.legs-done/leg-06a-store-api-core.md) | Store (SQLite/ent), API core, draft, batches |
| [6b](03.legs-done/leg-06b-api-core-regions.md) | The other core regions (subnets, pools, hosts, keys, zones…) |
| [7a](03.legs-done/leg-07a-api-regions.md) | Shared networks, groups, classes, failover peers |
| [7b](03.legs-done/leg-07b-api-blocks.md) | Conditionals, events, functions, expression trees |
| [8a](03.legs-done/leg-08a-api-container.md) | API container running beside isc-dhcpd |
| [8b](03.legs-done/leg-08b-helper-deploy.md) | Restart helper, deployments, drift check |
| [8c](03.legs-done/leg-08c-reconcile-ddns.md) | Reconcile, DDNS feedback, audit retention |
| [9a](03.legs-done/leg-09a-profile-checks.md) | Site profile mechanism, ns10 ranges and checks |
| [9b](03.legs-done/leg-9b-leases-grid.md) | Leases mirror, free-address grid (reservation pairs dropped) |
| [10a](03.legs-done/leg-10a-frontend-backend.md) | Backend for the web front end (sessions, static serving) |
| [10b](03.legs-done/leg-10b-frontend-shell.md) | Front-end shell, draft and deploy flow, global settings |
| [10c](03.legs-done/leg-10c-frontend-regions.md) | Core region pages, batch page |
| [11](03.legs-done/leg-11-cut-over-from-dhcpres.md) | Cut-over from dhcpres: import and first deployment 2026-11-29/30. Done in practice; its leg note is planned as a distant leg (B-057, timeline N10) |
| [12](03.legs-done/leg-12-api-cleanup.md) | API cleanup (parked minors B-002–B-016, B-065, B-067) |
| [13a](03.legs-done/leg-13a-entity-ids-model.md) | Entity ids in the model and in the file (`# mooring-id:` markers) |
| [13b](03.legs-done/leg-13b-entity-ids-api.md) | API and web address everything by id; rename cascade. 13c (first deployment that wrote the markers) done by Dan 2026-12-04 |
| [14a](03.legs-done/leg-14a-drift-watch.md) | Drift watch, SSE `/v1/events`, drift-aware writes, reconcile rebase |
| [14b](03.legs-done/leg-14b-ranges-panel.md) | Subnet ranges panel, Stage check |
| [15a](03.legs-done/leg-15a-config-prep.md) | Config prep: `deny client-updates`, `dyn-` names, required `ddns-hostname` |
| [15b](03.legs-done/leg-15b-event-generator.md) | Event generator: 15b-1 helper events, 15b-2 API events and gate, 15b-3 web events and restart button |
| [15c](03.legs-done/leg-15c-change-history.md) | Change history, search, restore as draft |
| [15d](03.legs-done/leg-15d-dns-reconciliation.md) | DNS reconciliation (AXFR probe, conditional writes, repair table) |
| [15e](03.legs-done/leg-15e-watches-lifecycle.md) | Watches, last seen, stale and delete lifecycle, lifecycle settings and web section. Deployed 2026-12-12; delete turned on by Dan |
| [fix](03.legs-done/fix-param-expressions.md) | `= expression` on server parameters: parked 2026-11-21, done in 15a (B-033) |
| [16a](03.legs-done/leg-16a-retire-pair-checks.md) | Retired the pair-era ns10 checks (N2); PR #63, on ns10 d5ea554 |
| [16b](03.legs-done/leg-16b-leases-no-polling.md) | No status polling in `mooring-leases`; the API triggers its reads (N3); PR #65, on ns10 09f9e43 |
| [17](03.legs-done/leg-17-ui-redesign.md) | UI redesign 17a–17e (N11): `/api/v1`, shell, entity pages, Settings, async deploy console and live log, export, `/v1` retired; last PR #98, on ns10 4f6769c |
| [18](03.legs-done/leg-18-lifecycle-dns-follow-ups.md) | Lifecycle and DNS follow-ups (N4): 18a deletion safety (PR #90), 18b minors (PR #100); on ns10 fa39812 |
| [19](03.legs-done/leg-19-session-event-stream.md) | Session event stream (N8a): the GUI stream ends on logout, expiry and token deletion; PR #104, on ns10 c1fb6b4 |
| [20](03.legs-done/leg-20-event-pipeline-reliability.md) | Event pipeline reliability (N1): spool epoch, self-healing cursor and spool, helper health, #77/#96/#97; PRs #105–#107, #110, on ns10 500da1c |
| [22](03.legs-done/leg-22-ui-polish.md) | UI polish (N8, N12): silent failures, one entity-page shell, serving and wording, batch, API and Settings minors, blocks editor; last PR #145, on ns10 1bb209c |
| [21](03.legs-done/leg-21-event-history-edges.md) | Event and history edges (N5): history gaps, restore wording, spool healing, gate reasons, slow browsers keep the stream, test gaps; last PR #150, on ns10 d3ce080 |
| [23](03.legs-done/leg-23-api-refactor.md) | API refactor (N6): Stage agrees with the batch test, one socket helper, batch body decoded once, `blocks.go` split, tests send ids; last PR #163, on ns10 4fe522a |
| [24](03.legs-done/leg-24-conf-edges.md) | Conf and semantics edges (N7): DNS warnings by effective values, renames ignoring case, `set_by_expression`, loaded file compared by content; PRs #173–#177, on ns10 76e8e5c |
| [25](03.legs-done/leg-25-small-minors.md) | Small API, model and ops minors (N9): four bugs, pruning of sessions and drift events, lease bookkeeping, wording, web and tests; PRs #215–#220, on ns10 a045093 |
| [26](03.legs-done/leg-26-helper-progress-signal.md) | Helper progress signal (N13): a hung log or event stream is noticed, repaired and reported; PR #228, on ns10 c06e5d7 |
| [27](03.legs-done/leg-27-deployment-retention.md) | Deployments pages, preserved copies, retention (N15): old deployments and their backups are removed by rule, a preserved copy stays; PRs #232, #233, #238, on ns10 249f19e |
| [28](03.legs-done/leg-28-deployment-details.md) | Deployment details (N16): path back to the list, the whole file, what a deployment changed and what restoring it would change; PR #243, on ns10 7fe8370 |
| [29](03.legs-done/leg-29-durable-batches.md) | Atomic records, and batches on DBOS (N17, slices A and B): a stop at a bad moment loses no record, and a batch sent again is not applied twice; PRs #256, #258, on ns10 649d75a |
| [30](03.legs-done/leg-30-dns-records.md) | DNS records of stale hosts on DBOS (N17, slice C): the DNS work is followed to its end and the true outcome recorded; with the fix of issue #261; PRs #262, #263, on ns10 bf7edd8 |
| [31](03.legs-done/leg-31-change-sets.md) | Change sets on DBOS (N17, slice E): stage and deploy as one operation that survives a stop, Operations > Activity; with the fix of issue #266; PRs #267, #268, on ns10 b4afd30 |
| [32](03.legs-done/leg-32-deployments.md) | Deployments and restores on DBOS (N17, slice D): an interrupted one is brought to a true end or asks; PR #271, on ns10 d742006 |
| [33](03.legs-done/leg-33-dbos-status.md) | DBOS status view (N18): what DBOS has open or left over, on Operations > Activity; PR #275, on ns10 b9cad95 |
| [34](03.legs-done/leg-34-pagination.md) | Pages on every long list (N19): all lists page like Deployments, live lists count new rows; PR #281, on ns10 5641437 |

## Other finished items

Finished outside a numbered leg; never shipped to ns10.

| Item | Done |
| --- | --- |
| [Legs index](03.legs-done/item-2026-12-11-legs-index.md) | 2026-12-11 · PR #60 |
| [Legs index rule](03.legs-done/item-2026-12-11-legs-index-rule.md) | 2026-12-11 · PR #61 |
| [Docs auto-merge](03.legs-done/item-2026-12-11-docs-auto-merge.md) | 2026-12-11 · PR #62 |
| [Tracking page roles](03.legs-done/item-2026-12-12-tracking-page-roles.md) | 2026-12-12 · PR #67 |
| [One file per tracked item](03.legs-done/item-2026-12-12-one-file-per-item.md) | 2026-12-12 · PR #68 |
| [Tracking check](03.legs-done/item-2026-12-12-check-tracking.md) | 2026-12-12 · PR #69 |
| [B-057 as a distant leg](03.legs-done/item-2026-12-12-b057-distant-leg.md) | 2026-12-12 · PR #70 |
| [Tracking records auto-approved](03.legs-done/item-2026-12-12-tracking-auto-approval.md) | 2026-12-12 · PR #71 |
| [Address outside every subnet is refused](03.legs-done/item-2026-12-23-address-outside-subnets.md) | 2026-12-23 · PR #180 |
| [Warning when a client's name can forge dhcpd log lines](03.legs-done/item-2026-12-23-client-name-line-break.md) | 2026-12-23 · PR #182 |
| [Housekeeping: brief template, URI reference, old worktrees](03.legs-done/item-2026-12-23-housekeeping.md) | 2026-12-23 · PR #184 |
| [One screen, one menu: Settings and DHCP config](03.legs-done/item-2026-12-23-one-screen-one-menu.md) | 2026-12-23 · PRs #188, #189, #190 |
| [DHCP config above Network in the area bar](03.legs-done/item-2026-12-23-dhcp-config-above-network.md) | 2026-12-23 · PR #192 |
| [One look for edit, delete and batch buttons](03.legs-done/item-2026-12-23-unified-buttons.md) | 2026-12-23 · PRs #194, #196 |
| [A rename leaves the DNS hostname alone](03.legs-done/item-2026-12-23-rename-keeps-dns-hostname.md) | 2026-12-23 · PR #199 |
| [The Deploy page follows the draft](03.legs-done/item-2026-12-23-deploy-page-follows-draft.md) | 2026-12-23 · PR #202 |
| [The reservation breadcrumb returns to where the user started](03.legs-done/item-2026-12-23-reservation-breadcrumb.md) | 2026-12-23 · PR #207 |
| [A nested block cannot be added to an empty switch branch](03.legs-done/item-2026-12-23-empty-switch-branch.md) | 2026-12-23 · PR #222 |
| [One date and time format](03.legs-done/item-2026-12-24-date-and-time-format.md) | 2026-12-24 · PRs #235, #237 |
| [Automatic clean-ups keep the newest deployments](03.legs-done/item-2026-12-24-clean-ups-keep-newest.md) | 2026-12-24 · PR #245 |
| [Leg 26: first day on ns10 checked](03.legs-done/item-2026-12-25-leg-26-first-day-check.md) | 2026-12-25 · no PR |
| [Saving the retention rules removes nothing](03.legs-done/item-2026-12-25-save-does-not-clean.md) | 2026-12-25 · PR #278 |
