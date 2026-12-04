# Leg 13b: the API and the web UI address entities by id

Status: **planned 2026-12-04**, building (Dan: "merge 13a, continue with 13b after the checkpoint"). Branch `leg/13b-entity-ids-api` from main 7145ddb.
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

Not started.

## 5. Results

## 6. Notes for later legs

## 7. Decision log

1. 2026-12-04, Dan: merge 13a; continue with 13b after the checkpoint.
2. Plan, 2026-12-04, Claude's call: rulings 13b-1 to 13b-3 (§2).
