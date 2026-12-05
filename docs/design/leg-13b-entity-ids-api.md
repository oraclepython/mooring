# Leg 13b: the API and the web UI address entities by id

Status: **done 2026-12-05**: built 2026-12-04, merged (4d8b5a4) and deployed on Dan's go; focused whole-branch review and its fixes (#26–#32) merged and deployed 2026-12-05 (main af813f6) (Dan: "merge 13a, continue with 13b after the checkpoint"). Branch `leg/13b-entity-ids-api` from main 7145ddb.
Spec: [`2026-12-04-entity-ids-design.md`](2026-12-04-entity-ids-design.md) §5.5, §5.7, §5.8. Plan: [`../plans/leg-13b-entity-ids-api.md`](../plans/leg-13b-entity-ids-api.md).

## 1. Scope

- `POST /v1/ids`; every family addressed by id; create with id; ids in every answer; `?name=` lookups.
- References by id with rename cascade; site profile by subnet id.
- Blocks and comments by id; `reserved_comment`; findings carry ids.
- Batch checks by id (`wrong_kind`, `created_later`, `id_taken`), `entities` in batch answers; `W-id-*` and identities on import/reconcile/drift.
- The web UI, family by family, in the same tasks.
- Out of scope (13c): the ns10 upgrade and first marker-writing deployment.

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 13b-1 | The web changes of design §5.8 move from 13c into 13b, per family | `schema.d.ts` is generated from the spec and type-checked by the gate: API paths and pages must change together for main to stay green | 13c is only the deploy |
| 13b-2 | A reservation's read-only `subnet` becomes the subnet's id, with `subnet_label` (`<network>_<prefix>`) for display | references are ids (D-1); the list still needs a readable heading | one extra field |
| 13b-3 | Groups, classes, subclasses, shared networks and peers change API only | they have no web pages yet (10d) | none |

## 3. Acceptance

- `scripts/gate.sh --web` green; Go e2e and web e2e (`MOORING_E2E=1 go test ./deploy/e2e -count=1`) pass.

## 4. Progress

Done; see §5. The scratch ledgers (`.superpowers/sdd/leg-13b-entity-ids-api/`, `fix-25/`, `review-fixes/`) are not needed to resume.

## 5. Results

| Task | Built | Commit |
| --- | --- | --- |
| 1 Id foundation (`POST /v1/ids`, parent labels by id) | done | 3fd2bb4 |
| 2 Reservations by id (API + web) | done | dfe5b74 |
| 3 Subnets, pools, ns10 profile keyed by subnet id | done, 1 fix round (create then edit in one batch) | 859bc9e, b6d58ed |
| 4 Shared nets, groups, classes, subclasses, peers | done | 2f3a941 |
| 5a Keys, zones, option spaces and definitions | done | e00e763 |
| 5b References by id, renames rewrite them | done | 3d5e251 |
| 6 Comments by id, findings and effects carry ids | done | 44f16cc |
| 7 Batch checks by id, identity reporting | done | 0c0a1a5 |

- Merged 4d8b5a4 and deployed to ns10 (2026-12-04, Dan's go given in advance). Leg 13c (first marker-writing deployment) done by Dan the same night: every block on ns10 carries its `# mooring-id:` marker; drift false.
- **Issue #25** (found by Dan in use: a host declared in subnet .40 with a .30 fixed address was accepted silently): new L3 error `S-host-scope`; `POST /v1/draft/validate` lists the head's error findings and the deploy page shows them. 8caa1ed, merged d7fe883, deployed. Dan's decisions in §7 entry 9.
- **Focused review** (Dan chose focused over full, 2026-12-05): secrets, rename cascade, batch rules, host renames by id, profile upgrade, comment anchors, finding/effect ids. 0 critical, 1 important, 6 minor; no secret leak. Dan: fix all. One issue and branch each:

| Issue | Fix | Branch commit |
| --- | --- | --- |
| #26 draft view lacked reference effects | `Pipeline.DraftEffects` builds them for write answers and the draft view | 7bceba2 |
| #27 new references labelled as followed renames | a reference effect needs a base holder (same holder id and kind) that named the old name | ddf4eb2 |
| #28 echoing `class_name` refused after a rename | a permit's `class_name` is display-only on write | 3403cdc |
| #29 batch read head/base outside the lock | `ChangeDesc.Prepare` hook under the pipeline lock; R7-c base check and the batch's "before" model there | b6512a2 |
| #30 any id-shaped string counted as a batch reference | reference fields only (`parent`, `subnet`, `members_of`, `failover_peer`, `key`, `class`, comment anchors) | 174d76f |
| #31 ns10 profile dropped a differing old-key entry silently | kept and reported as warning `ns10-profile-conflict`; a write of that subnet's ranges drops it | 8aceb0f |
| #32 dead `ComposeRenames` | removed | f09a9f8 |

  Trial merge gate --web green and Go e2e green; main fast-forwarded to af813f6 and deployed to ns10 2026-12-05 (drift false, draft 0 changes / 7 warnings).
- Dispatches: sonnet 13 (8 tasks, 1 fix round, #25, the review, 3 fix groups) + 2 resumes; opus 0. No sonnet miss.

## 6. Notes for later legs

- Deferred minors are in the backlog (B-093 to B-102).
- Subagents write a Sonnet co-author trailer; the controller amends to the session's attribution line before pushing (B-102).
- ns10 keeps data backups and old images back to c1eb1ae (each data backup holds the TSIG secret); prune with Dan's go (B-101).
- 9b (reservation pairs, free grid, leases view) builds on the id-keyed profile and should decide twin linking by id (B-056, B-092).

## 7. Decision log

1. 2026-12-04, Dan: merge 13a; continue with 13b after the checkpoint.
2. Plan, 2026-12-04, Claude's call: rulings 13b-1 to 13b-3 (§2).
3. Build, Claude's call: parent labels become the region's id; `POST /v1/ids` registered as a plain handler (no draft write, no If-Match), CSRF as every non-GET.
4. Build, Claude's calls (ledger rulings R2-a..R7-f): host renames derived by id in the pipeline; summaries name ids; pools and subclasses flat; ns10 profile data keyed by subnet id, upgraded on read; create then edit one new entity in one batch accepted (closes B-072); comment ids derived from the id anchor (change once at this upgrade, then survive renames); drift reports W-id-missing per base marker when the live file has none.
5. 2026-12-04, Dan: a pool's permits are objects (`members_of` class id + `class_name`, or `text`).
6. 2026-12-04, Dan: "merge and deploy after task 7 without asking. We'll deal with the issues after."
7. 2026-12-04, Dan: token rotation after a token was printed in the session (Dan ran create and delete himself); the marker deployment on ns10 (13c), done by Dan after a draft change of his own.
8. 2026-12-05, Dan: the focused whole-branch review, not the full one.
9. 2026-12-05, Dan (issue #25): a host's fixed addresses must lie inside the network/netmask of the subnet it is declared in (nearest enclosing subnet, also through groups; a host declared in a shared network: inside one of its subnets; global: no constraint); no classful logic, the rest is the administrator's duty; several addresses allowed when all are in that subnet; refuse with 422 on writes and batches, show at validation and deployment, report on import, reconcile and drift; follow dhcpd's scoping. DHCP classes are out of scope (no fixed addresses).
10. 2026-12-05, Dan: merge and deploy #25; fix all seven review findings; merge and deploy them.
11. 2026-12-05, Claude's calls (review fixes): A26 one `DraftEffects` builder; A27 followed-only reference effects; B28 compared companions display-only, `subnet_label` keeps its refuse-when-sent rule (#28 narrowed, noted on the issue); B31 differing old-key ranges kept and warned; C30 reference fields only; C29 `Prepare` hook under the lock.
