# Leg 13a: entity ids in the model and the file

Status: **built 2026-12-04**, awaiting Dan's review and merge go (after `design/entity-ids`). Branch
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

Done; see §5. Ledger (scratch): `.superpowers/sdd/leg-13a-entity-ids-model/`.

## 5. Results (built 2026-12-04)

| Task | Commits | Built |
| --- | --- | --- |
| 1 | 9fd792a, 669e199 | `model/ids.go` (`Kind`, `NewID` UUIDv7, `ParseID`, `DerivedID` v8, `KindOf`); `ID` on every entity; one id family per kind, uuid part unique across kinds; `g-`/`b-` forms replaced (API patterns, fixtures); fix round: a block id of another kind than the block → 400 |
| 2 | ec253c2, fe9c4fa | `ModelVersion` 3; v1/v2 decode: legacy `g-`/`b-` ids → `DerivedID(kind, "legacy\x00"+old)`, missing ids derived from parent id + natural key (else anchor path), in walk order; fix round: legacy define ids |
| 3 | 119a3db | renderer writes `# mooring-id: <id>` first inside every carrier's braces (none in elsif/else, option space/def, one-line subclass, global); importer takes a first-place marker as the id; `render.StripMarkers` (tests only), `render.IDsRecovered` in the self-check |
| 4 | b081822 | `ImportReport.IDs` (`W-id-malformed`, `W-id-duplicate`, `W-id-missing`, `W-id-misplaced`) and `Marked`; every marker line becomes an id or a finding; `CarryIDs(base, marked) []Identity` (kept / matched / new), natural keys for subnets, pools, subclasses; reconcile keeps marked ids and returns `Identities` |
| fix wave | 8a8f924 | review I1: the draft's comment check copies ids only for unmarked kinds (`render.HasMarker`), so a lost marker fails a write; I2: `TestDerivedIDGolden` pins literal derived ids; stale docs |

Acceptance met: `scripts/gate.sh` green with the pinned-dhcpd run on renders carrying markers; fixtures unchanged, goldens compare `StripMarkers` output. Whole-branch review (sonnet): ready with fixes, C0 I2 M6; I1, I2 fixed, minors ruled (§7).

## 6. Notes for later legs

- 13b carries: `POST /v1/ids`; id paths for every family; create with `id` (409 `id_taken` also for a uuid used by another kind — today a cross-kind clash is 422 from validation); references by id with rename cascade; profile re-keyed by subnet id; `W-id-*` and reconcile `Identities` on the import/reconcile/drift answers; `reserved_comment` for a comment shaped like the marker.
- Derived ids are permanent once a v3 revision is stored: `TestDerivedIDGolden` must never be edited to pass.
- `rendered_equal` and draft adopt stay byte-exact: on ns10 they read false until the first deployment writes the markers (13c, Dan's go).
- `render.SetRenderHook` is exported (test seam used by `internal/draft` tests); B-088.
- Until 13b, API parents keep the `group:<id>` spelling with the new id form (ruling 13a-4).

## 7. Decision log

1. Design, 2026-12-04, Dan: D-1–D-8 (design §3); design approved.
2. Plan, 2026-12-04, Claude's call: rulings 13a-1 to 13a-4 (§2).
3. 2026-12-04, Dan: options (and statements) keep being addressed by name and stay contained in their entity's body, for now (confirms the design's non-goal).
4. Build, 2026-12-04, Claude's call: Tasks 3 and 4 re-cut — the importer's happy path moved into Task 3, because the self-check re-imports every render.
5. Build, Claude's call: one id family per kind; Task 1 seeded derived ids by path, Task 2 by parent id + natural key.
6. Review, Claude's call: natural-key matching stays unscoped by parent (13a-3); the cross-kind 409 and `reserved_comment` go to 13b; `NewBlockID`'s panic on an unknown kind is unreachable (kind validated first), B-089; outcome `new` also covers an unmarked entity keeping its import id (the design's meaning).
