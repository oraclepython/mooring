# Leg 13a: entity ids in the model and the file

Status: **planned 2026-12-04**, awaiting Dan's review of the plan. Branch
`leg/13a-entity-ids-model`, stacked on `design/entity-ids` (not merged).
Spec: [`2026-12-04-entity-ids-design.md`](2026-12-04-entity-ids-design.md)
§5.1–5.4, §5.6, §7. Plan:
[`../plans/leg-13a-entity-ids-model.md`](../plans/leg-13a-entity-ids-model.md).

## 1. Scope

- Every entity kind gets a `<kind>=<uuid>` id in the model (v3), unique
  across kinds; the `g-`/`b-` ids move to the new form.
- Old model JSON (v1, v2) decodes with derived ids, stable on every decode.
- The renderer writes `# mooring-id: <id>` as the first line inside each
  carrier's braces; the importer reads it back (only there), reports
  `W-id-*`, and reconcile keeps ids (marker, then natural key, content,
  position).
- Out of scope (13b): API paths by id, `POST /v1/ids`, references by id with
  rename cascade, profile re-key, `W-id-*` and identity outcomes on API
  answers, `reserved_comment`. (13c): web UI, ns10 deploy.

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 13a-1 | References between entities stay names in the model; the API (13b) translates and cascades renames (design §5.5 revised) | ids inside the model would break round-trip of dangling/forward references | 13b carries the cascade |
| 13a-2 | Profile re-key by subnet id moves to 13b | the profile is opaque to the core model; it is keyed where the API reads it | none |
| 13a-3 | Natural keys are not scoped by parent | they are unique in a valid config, so a block moved by hand keeps its id | none |
| 13a-4 | Until 13b, API parents keep their `group:<id>` spelling with the new id form | no API shape change in 13a | transitional only |

## 3. Acceptance

- `scripts/gate.sh` green, including the pinned-dhcpd run on renders with
  markers.
- Goldens changed by marker lines only.

## 4. Progress

Not started.

## 5. Results

## 6. Notes for later legs

## 7. Decision log

1. Design, 2026-12-04, Dan: D-1–D-8 (design §3); design approved.
2. Plan, 2026-12-04, Claude's call: rulings 13a-1 to 13a-4 (§2).
3. 2026-12-04, Dan: options (and statements) keep being addressed by name and stay contained in their entity's body, for now (confirms the design's non-goal).
