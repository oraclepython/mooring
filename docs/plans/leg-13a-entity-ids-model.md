# Leg 13a: entity ids in the model and the file — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (sonnet subagents, controller verifies). Each task is dispatched from a brief in `.superpowers/sdd/leg-13a-entity-ids-model/task-N-brief.md` (skill `mooring-brief`).

**Goal:** every entity in the model has a `<kind>=<uuid>` id, kept across revisions, written into `dhcpd.conf` as the first comment inside its braces and read back from there on import and reconcile.

**Architecture:** generalise the existing Mooring id mechanism (`internal/conf/model/mooringid.go`: families, `AssignIDs`, `CarryIDs`, `fillIDs`, `checkIDs`) from groups and blocks to every entity kind, with the new id form; the renderer writes the marker, the importer reads it; old model JSON decodes with derived ids. No API shape change in 13a (13b).

**Tech Stack:** Go (stdlib, `github.com/google/uuid` already used by `internal/store/sqlite.go:493`).

**Spec:** `docs/design/2026-12-04-entity-ids-design.md` §3 (D-1–D-8), §5.1–5.4, §5.6, §7 (13a). Leg notes: `docs/design/leg-13a-entity-ids-model.md`.

## Global Constraints

- Id form (D-6): `<kind>=<uuid>`, uuid lower-case `8-4-4-4-12` hex. Kinds, exactly: `host`, `subnet`, `pool`, `shared-network`, `group`, `class`, `subclass`, `key`, `zone`, `failover-peer`, `if`, `switch`, `on`, `define`, `option-space`, `option-def`.
- New ids are UUIDv7 (`uuid.NewV7`); derived ids are SHA-256-based UUIDs with version nibble `8` and RFC 9562 variant bits.
- The uuid part is unique across all kinds in a model (D-5).
- The global scope has no id (D-8). `elsif`/`else`/`case`/`default` branches have no id.
- Marker line, exactly: `# mooring-id: <id>`; it is the first line after the block's `{`, indented like the body, before any ordinary comment or item (D-3, D-7). It is never an ordinary `Comment`.
- Marker carriers: every kind except `option-space` and `option-def`; `subclass` only in block form (`subclassBlock`, `render.go:215`); `define` only with a braced body; `if` in its own body only; `switch` before the first `case`.
- The id is Mooring-only: `MooringOnly` covers every entity's `ID`; the semantic diff and drift ignore ids and markers.
- `ModelVersion` = 3; versions 1 and 2 decode with derived ids (design §5.6).
- Golden renders (`ns10-anon`, render/export goldens, e2e expectations) change only by marker lines; regenerate them in the task that adds markers and say so in the commit body.
- No secrets in output; never read `template/`; never touch ns10; commit locally on `leg/13a-entity-ids-model`, explicit paths; gate `scripts/gate.sh` (with `--web` only if `web/` changes) prints `gate: green`, run without `| tail`. Commit trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. ns10's stored v2 model decodes to the same ids on every decode, and a v3 write of it keeps them (Task 2 test `TestDecodeV2StableIDs`).
2. A host whose marker survives a hand rename keeps its id through reconcile (Task 4 `TestCarryMarkerBeatsName`).
3. A copied block (same marker twice): the first keeps the id, the later gets another, `W-id-duplicate` (Task 4 `TestImportDuplicateMarker`).
4. An ordinary comment written above the marker inside the braces: the marker is misplaced, ignored, dropped, `W-id-misplaced` (Task 4 `TestImportMarkerNotFirst`).
5. A rendered file with markers passes the pinned `dhcpd -t` and its re-import recovers every marked id (Task 3 `TestSelfCheckRecoversIDs` + the gate's pinned-dhcpd run).

---

### Task 1: Id form and every entity carries an id (`internal/conf/model`)

**Files:** create `internal/conf/model/ids.go` (+ `ids_test.go`); modify `model.go` (ID fields), `mooringid.go`, `groupid.go`, `blockid.go`, `json.go`; callers of `ValidGroupID`/`ValidBlockID` and fixtures using `g-…`/`b-…` ids (`internal/api/{batch7a,batch7b,blocks,views,groups}_test.go`, `internal/deploy/deploy_test.go`, model tests); the `"^b-[0-9a-f]{8}$"` patterns in `internal/api/openapi.json` become the new form's pattern.

**Interfaces — Produces:**
- `type Kind string` with the 16 constants (`KindHost Kind = "host"`, … `KindOptionDef = "option-def"`); `Kinds []Kind` in the order above.
- `NewID(k Kind) string` (UUIDv7); `ParseID(id string) (Kind, bool)` (form + known kind); `DerivedID(k Kind, seed string) string` (deterministic, see constraints).
- `ID string` field on `Host`, `Subnet`, `Pool`, `SharedNetwork`, `Class`, `Subclass`, `Key`, `Zone`, `FailoverPeer`, `OptionSpace`, `OptionDefinition` (existing on `Group`, `If`, `Switch`, `On`, `Define`), JSON key `"id"`.
- `KindOf(it any) (Kind, bool)`; `families` covers every kind; `ValidGroupID`/`ValidBlockID` keep their names and accept the new form of their kinds (`group`; `if|switch|on|define`).
- `AssignIDs`, `CarryIDs`, `checkIDs` work on all kinds; `checkIDs` refuses a repeated uuid part across kinds: `model: <path>: repeated id <uuid>`.

- [ ] Test first (`ids_test.go`): `TestNewIDForm` (each kind → matches `^<kind>=[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`); `TestParseID` (`host=…` → host,true; `hosts=…`, `host:…`, `host=ABC…`, `=…` → false); `TestDerivedIDStable` (same seed → same id, version nibble 8); `TestAssignIDsAllKinds` (import a fixture with one of each kind → every entity has a valid id of its kind, none on Global); `TestCheckIDsUUIDAcrossKinds` (`host=U` and `subnet=U` → error). Watch them fail.
- [ ] Implement; update the existing id tests and fixtures to the new form.
- [ ] Gate green. Commit `model: every entity has a <kind>=<uuid> id (leg 13a)`.

### Task 2: Old model JSON decodes with derived ids (`internal/conf/model/json.go`, `mooringid.go`)

**Interfaces — Consumes:** Task 1. **Produces:** `ModelVersion = 3`; `UnmarshalJSON` accepts 1, 2, 3; for 1 and 2, `fillIDs` derives every missing id.

Derivation (design §5.6): a named entity `DerivedID(kind, parentSeed + "\x00" + naturalKey)`, where `parentSeed` is the enclosing entity's derived id (`""` at top level) and the natural key is: host name; subnet `network/netmask`; pool its ranges' text joined by `,`; shared network, named group, class, key, zone, failover peer, option space, define by name; option definition `space.name`; subclass `class\x00data`. Unnamed (anonymous group, `if`, `switch`, `on`): `DerivedID(kind, "path\x00" + anchor path)`. An existing `g-`/`b-` id: `DerivedID(kind, "legacy\x00" + oldID)`. A collision on the uuid part adds `"\x00" + n` to the seed (n = 1, 2, …) as today.

- [ ] Test first: `TestDecodeV2StableIDs` (a v2 JSON fixture with hosts, subnets, a pool, `g-`/`b-` ids → decode twice → identical ids; re-encode is v3 and decodes to the same ids); `TestDecodeV2LegacyGroupID` (`g-0a1b2c3d` → `DerivedID(group, "legacy\x00g-0a1b2c3d")`); `TestDecodeV1` (no profiles, derived ids). Watch them fail.
- [ ] Implement.
- [ ] Gate green. Commit `model: v3 model JSON, old revisions decode with derived ids (leg 13a)`.

> **Ruling (controller, 2026-12-04):** Tasks 3 and 4 are re-cut. Once markers are rendered, the self-check's re-import must read them, so Task 3 also carries the importer's happy path (a valid marker in first place gives the id and is not kept as a comment) and `render.StripMarkers` for byte goldens; Task 4 keeps the warnings, misplaced/duplicate/malformed handling, `CarryIDs` outcomes and reconcile. Briefs are binding.

### Task 3: The renderer writes the marker (`internal/conf/render`)

**Interfaces — Consumes:** Task 1 (`ID`, `KindOf`). **Produces:** `const model.MarkerPrefix = "mooring-id:"`; `func model.MarkerLine(id string) string` → `"# mooring-id: " + id`; every carrier (Global Constraints) renders `MarkerLine(id)` as the first line after `{`.

- [ ] Test first (`render_test.go`): `TestRenderMarkerFirst` — a host with an Interior comment and a Before comment on its first item renders `host h\n{\n  # mooring-id: host=…\n  <comments…>`, marker before both; `TestRenderMarkerCarriers` — `if` (marker in the if body, none in elsif/else), `switch` (before the first `case`), subclass one-line form (no marker), option space/definition (none), Global (none); `TestSelfCheckRecoversIDs` (`selfcheck_test.go`) — render → re-import of a fixture with every carrier yields equal ids (needs Task 4's importer: write it now, expect it to pass after Task 4; mark `t.Skip("needs task 4")` only until then).
- [ ] Implement in `render.go` (`block`, `items`, the if/switch/on/define/subclass paths).
- [ ] Regenerate goldens (`ns10-anon` and every render/export golden, e2e text expectations) and check each diff holds only marker lines.
- [ ] Gate green, including the pinned-dhcpd run. Commit `render: write the mooring-id marker first inside every block (leg 13a)` (body: goldens changed by marker lines only).

### Task 4: Import reads the marker; identity on reconcile (`internal/conf/model/import.go`, `mooringid.go`, `internal/draft/{reconcile,comments}.go`, `internal/conf/render/selfcheck.go`)

**Interfaces — Consumes:** Tasks 1–3. **Produces:**
- `ImportReport.IDs []IDFinding` with `type IDFinding struct { Pos pos.Pos; Code string; ID string }`, codes `W-id-malformed`, `W-id-duplicate`, `W-id-missing`, `W-id-misplaced`; `ImportReport.Marked map[string]bool` (ids taken from markers).
- Import rules (design §5.4, D-7): a comment line matching `^#\s*mooring-id:\s*(\S+)\s*$` that is the first comment inside a carrier's braces gives the block its id if `ParseID` succeeds with the block's kind and no earlier block of the file used it; it is not kept as a `Comment`. Wrong form or kind → `W-id-malformed`; repeat → `W-id-duplicate` (first keeps); a marker line anywhere else → dropped, `W-id-misplaced`; a carrier without a valid marker → `W-id-missing`. Unmarked entities get `NewID`.
- `CarryIDs(base *Model, marked map[string]bool) []Identity` with `type Identity struct { ID string; Kind Kind; Path string; Outcome string }`, outcomes `kept` (marker), `matched` (natural key, content or path pass, as today's passes, natural keys as in Task 2), `new`. Marked ids are never replaced; a base entity claimed by a marker is not matched again.
- `draft.reconcile` passes `rep.Marked`; `commentCheck` copies ids by path only for kinds without a marker; `render.Compare` requires equal ids for marker carriers (error `render self-check: <path>: id not recovered`).

- [ ] Test first: `TestImportMarker` (marker → id, no Comment kept); `TestImportMarkerNotFirst` (ordinary comment then marker → misplaced, id not taken); `TestImportMarkerOutside` (marker at top level → misplaced, dropped); `TestImportDuplicateMarker`; `TestImportMarkerWrongKind` (`subnet=…` inside a host → malformed); `TestImportNoMarkers` (first import: all `W-id-missing`, all ids new); `TestCarryMarkerBeatsName` (base host `a` id X; live file host `b` with marker X → id X, outcome kept); `TestCarryNaturalKey` (no marker, same name → matched); `TestCarryHandRenameNoMarker` (no marker, renamed → new); reconcile test in `internal/draft` (marker ids kept through `Reconcile`). Remove the `t.Skip` in `TestSelfCheckRecoversIDs`. Watch them fail.
- [ ] Implement.
- [ ] Gate green. Commit `model: import reads the mooring-id marker, reconcile keeps ids (leg 13a)`.

---

Close-out: whole-branch sonnet review, one fix wave, `mooring-checkpoint`. Nothing deployed: markers reach ns10 with 13c, behind Dan's go.
