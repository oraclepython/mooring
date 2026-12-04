# Leg 13b: the API and the web UI address entities by id

Status: **built 2026-12-04**, merged and deployed on Dan's go (Dan: "merge 13a, continue with 13b after the checkpoint"). Branch `leg/13b-entity-ids-api` from main 7145ddb.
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

## 4. Progress (2026-12-04)

| Task | State |
| --- | --- |
| 1 Id foundation | done, 3fd2bb4 |
| 2 Reservations by id (API + web) | done, dfe5b74 |
| 3 Subnets, pools, profile | done, 859bc9e + b6d58ed (create then edit in one batch) |
| 4 Shared nets, groups, classes, subclasses, peers | done, 2f3a941 |
| 5a Keys, zones, option spaces and definitions | done, e00e763 |
| 5b References by id, renames rewrite them | done, 3d5e251 |
| 6 Comments by id, findings and effects carry ids | done, 44f16cc |
| 7 Batch checks by id, identity reporting | done, 0c0a1a5 |

Every task controller-verified (gate --web re-run green, diff scanned); Go e2e green after each. Sonnet 8 dispatches + 1 fix round + 1 rate-limit resume, opus 0. Task 5 split into 5a/5b. The whole-branch review runs after the merge and deploy (Dan).

## 5. Results

## 6. Notes for later legs

## 7. Decision log

1. 2026-12-04, Dan: merge 13a; continue with 13b after the checkpoint.
2. Plan, 2026-12-04, Claude's call: rulings 13b-1 to 13b-3 (§2).
3. Build, Claude's call: parent labels become the region's id; `POST /v1/ids` registered as a plain handler (no draft write, no If-Match), CSRF as every non-GET.
4. Build, Claude's calls (ledger rulings R2-a..R7-f): host renames derived by id in the pipeline; summaries name ids; pools and subclasses flat; ns10 profile data keyed by subnet id, upgraded on read; create then edit one new entity in one batch accepted (closes B-072); comment ids derived from the id anchor (change once at this upgrade, then survive renames); drift reports W-id-missing per base marker when the live file has none.
5. 2026-12-04, Dan: a pool's permits are objects (`members_of` class id + `class_name`, or `text`).
6. 2026-12-04, Dan: "merge and deploy after task 7 without asking. We'll deal with the issues after."
