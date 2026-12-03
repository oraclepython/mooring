# Leg 9a: site profile mechanism and the ns10 checks — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task (Dan, 2026-12-03: sonnet subagents for coding, controller reviews). Each task is dispatched from a brief in `.superpowers/sdd/leg-09a/task-N-brief.md` (skill `mooring-brief`), which adds line anchors; this plan fixes the decisions.

**Goal:** a compiled-in site profile mechanism and the `ns10` profile (ranges, C2, ns10 C3, pair/twin/DNS warnings), plus record-only deployments for changes that leave `dhcpd.conf` unchanged.

**Architecture:** profile data lives in the revision document (`Model.Profiles`, model_version 2, upgrade on read). The draft pipeline runs the enabled profile's checks next to `semantic.Analyze`, so R24 baseline-relative blocking and warnings work unchanged. Profile routes are ordinary write routes (single and batch) contributed by the profile; deploy/restore skip install and restart when the target renders like the base.

**Tech Stack:** Go (current stable), ent + modernc SQLite, Atlas migrations via `go generate ./internal/store`.

**Spec:** `docs/design/leg-09a-profile-checks.md` (approved by Dan 2026-12-03).

## Global Constraints

- No ns10 names, addresses or rules in `internal/conf/...`, `internal/draft`, `internal/store` or the core API routes: everything ns10 lives in `internal/profile/ns10` (and its API glue).
- Every subagent on sonnet; never read `template/`; never touch ns10; commit locally only.
- `model_version` 2; versions 1 and 2 read; only 2 written; stored rows never rewritten.
- Without `MOORING_PROFILE`, behaviour and every existing test are unchanged; `/v1/profile/…` answers 404.
- Gate: `scripts/gate.sh` prints `gate: green` after every task.
- Commit trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A range-only change must not be answered `changed: false` (R16) and must not count as drift (the live file has no profile data).
2. A reconcile of a hand-edited live file must keep the base's `profiles` and must not be refused for profile errors.
3. A version-1 revision (ns10 today) must decode, be deployable/restorable, and a restore of it must keep working.
4. A renamed host keeps its pre-existing profile findings pre-existing (IDs use the core `Host(name)` form).
5. Deleting a subnet that has ranges: refused alone (`ns10-orphan`), accepted in one batch with the range delete.

Each has a test in the owning task below.

---

### Task 1: Model and store — `Profiles`, model_version 2

**Files:**
- Modify: `internal/conf/model/model.go` (`ModelVersion`, `Model`), `internal/conf/model/json.go` (`marshal`, `UnmarshalJSON`), `internal/conf/model/validate.go:52-63`
- Modify: `internal/store/sqlite.go:160,430` (version checks)
- Modify: `internal/draft/draft.go` (no-change rule after `equiv.Diff`), `internal/draft/reconcile.go` (carry profiles before `sameModel`)
- Test: `internal/conf/model/json_test.go`, `internal/store/store_test.go`, `internal/draft/draft_test.go`, `internal/draft/reconcile_test.go`

**Interfaces — Produces:**
- `const ModelVersion = 2`
- `type Model struct { Version int; Global *Global; Profiles map[string]json.RawMessage }` — JSON top-level key `"profiles"`, omitted when empty; each value must be a JSON object (else UnmarshalJSON refuses).
- `func (m *Model) ProfilesEqual(o *Model) bool` — compact-JSON equality of the two maps (nil == empty).
- `Masked()` and every deep copy keep `Profiles` (never masked: profile data holds no secrets).

- [ ] **Step 1: Failing tests**
  - `TestModelV1Upgrade`: a document `{"model_version":1,"global":{…}}` decodes; `Version == 2`; `Profiles == nil`.
  - `TestModelProfilesRoundTrip`: a model with `Profiles{"x": {"a":1}}` marshals with top-level `"profiles"`, decodes equal; a model without profiles marshals with no `"profiles"` key.
  - `TestModelRefusals`: version 3 → error; `"profiles":{"x":1}` → error; unknown top-level key `"foo"` → error.
  - `TestStoreReadsV1`: a revision stored with `ModelVersion: 1` reads back; storing a new revision with `ModelVersion: 1` is refused (`ErrModelVersion`).
  - `TestApplyProfileOnlyChange` (draft): an edit that only sets `m.Profiles["x"]` commits (not `NoChange`); the same edit again is `NoChange`.
  - `TestDriftIgnoresProfiles`: base with profiles, live file = base's rendering → `live.SemanticallyEqual` true (equiv compares `Global` only; pin it).
  - `TestReconcileKeepsProfiles`: base with `Profiles`, live file hand-edited (one host added) → the reconciled revision has the base's `Profiles`; with no file change → `NoChange`.
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/conf/model/ ./internal/store/ ./internal/draft/ -run 'V1Upgrade|ProfilesRoundTrip|ModelRefusals|ReadsV1|ProfileOnly|DriftIgnores|ReconcileKeeps'`
- [ ] **Step 3: Implement.** Decode accepts 1 or 2 and sets `Version = ModelVersion`; top-level keys allowed: `model_version`, `global`, `profiles`. Store: read accepts `1 <= v <= ModelVersion`; write requires `== ModelVersion`. Apply's no-change test becomes `len(same)==0 && no secret change && head.model.ProfilesEqual(m)`. Reconcile sets `m.Profiles = base.model.Profiles` (copy) before `sameModel`.
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `model: profiles in the revision document, model_version 2 (leg 9a)`

### Task 2: Profile mechanism (core side)

**Files:**
- Create: `internal/profile/profile.go`, `internal/profile/profile_test.go`
- Modify: `internal/draft/draft.go` (`Pipeline.Profile`, analyze sites), `internal/draft/l3.go:136`, `internal/draft/reconcile.go:91-97`, `internal/draft/effects.go` (profile effects helper)
- Modify: `internal/api/server.go` (`Config.Profile`), `internal/api/routes.go` (`writeRoutes` per server, `lookupWrite`/`knownShape` as methods), `internal/api/batch.go:274-315` (`planOp` as method, path message names `/v1/profile`), `internal/api/views.go:175` (profile effects in the draft view)
- Modify: `cmd/mooring-api/main.go` (`MOORING_PROFILE`, `-profile`; unknown name refuses to start; `RegisterProfile()`)
- Test: `internal/draft/profile_test.go`, `internal/api/profile_test.go`, `cmd/mooring-api/main_test.go`

**Interfaces — Produces** (package `profile`):
```go
type Profile interface {
    Name() string
    // Check returns the profile's findings for m (Error and Warning), IDs in the core form.
    Check(m *model.Model) ([]model.SemanticFinding, error)
    // Effects lists the changes of the profile's own data from base to head.
    Effects(base, head *model.Model) []Effect
    // Writes are the profile's write routes (single request and batch op).
    Writes() []Write
    // Reads are its GET routes.
    Reads() []Read
}
type Effect struct{ Subject, Key, Old, New, Kind string } // Kind: changed|added|removed
type Write struct {
    Method, Pattern string // Pattern under /v1/profile/, ServeMux syntax
    Status int             // 0 = 200
    // Plan returns the edit, the change summary, the targets for the batch rules
    // (Entity e.g. "profile/ns10/subnet/192.168.30.0_24", Removes/Adds keys), or a validate.Errors (400).
    Plan func(pv []string, body []byte) (edit func(*model.Model) error, summary string, t Target, err error)
    // View is the answer body after the write.
    View func(pv []string, m *model.Model) (any, error)
}
type Target struct{ Entity string; Adds, Removes []string }
type Read struct{ Pattern string; View func(pv []string, m *model.Model) (any, int, error) } // int: 200 or 404
func Register(p Profile)
func Lookup(name string) (Profile, bool)
```
- `draft.Pipeline` gains `Profile profile.Profile` (nil = none) and `func (p *Pipeline) analyze(m *model.Model) (core, prof []model.SemanticFinding, err error)`.
- `func (p *Pipeline) ProfileEffects(base, head *model.Model) []Effect` maps `profile.Effect` to `draft.Effect` (`EffectKind(e.Kind)`); appended next to `SecretEffects` in `Apply` and in `draftView`.
- `api.Config.Profile profile.Profile`; `func (s *Server) RegisterProfile()` registers `GET /v1/profile` (`{"name": …}`, or 404 `no_profile` problem when none) and, when a profile is set, its reads and writes (writes also join the server's batch route table).

**Rules (binding):**
- Apply: blocking = `NewFindings(head findings, core+prof, renames)` (profile errors block like core errors). Snapshot findings = core+prof.
- Reconcile: refuse only on `NewFindings(base.core, core)`; profile findings never refuse; the stored snapshot's findings are core+prof (so they become pre-existing). The reconcile response lists them like other findings.
- Import: unchanged (no profile data on first import).

- [ ] **Step 1: Failing tests** (a test-only fake profile in `internal/draft/profile_test.go` and `internal/api/profile_test.go`, with Check firing an Error `fake-err:Host(h)` when a host named `bad` exists and a Warning `fake-warn:global` always):
  - `TestApplyProfileErrorBlocks`: POST host `bad` → 422 with finding check `fake-err`; draft unchanged.
  - `TestApplyProfileWarning`: any write → `warnings` contains `fake-warn`.
  - `TestProfilePreExistingRename`: base already has host `bad` (pre-existing); renaming it is not refused (finding ID `fake-err:Host(bad)` → `Host(new)` mapping).
  - `TestReconcileProfileErrorNotRefused`: live file adds host `bad` → reconcile 201; response findings include `fake-err`; a later unrelated write is accepted (pre-existing).
  - `TestNoProfile`: server without profile: `GET /v1/profile` → 404 `no_profile`; a batch op on `/v1/profile/x` → 422 `not_allowed_in_batch`.
  - `TestProfileWriteSingleAndBatch`: the fake profile's `PUT /v1/profile/fake/{k}` works alone (ETag advances) and inside `POST /v1/draft/batch` mixed with a host POST, one revision.
  - `TestUnknownProfileRefusesStart` (main): `MOORING_PROFILE=nope` → serve returns an error naming `MOORING_PROFILE`.
- [ ] **Step 2: Run, watch them fail.**
- [ ] **Step 3: Implement** per the interfaces; `writeRoutes` stays the core table, the server keeps `s.writes = append(core, converted profile writes…)` and batch planning uses it.
- [ ] **Step 4: Gate green; every existing test unchanged.**
- [ ] **Step 5: Commit** `profile: site profile mechanism (leg 9a)`

### Task 3: The ns10 checks (pure)

**Files:**
- Create: `internal/profile/ns10/doc.go` (document type, decode/validate), `internal/profile/ns10/checks.go`, `internal/profile/ns10/checks_test.go`

**Interfaces — Produces:**
```go
type Doc struct{ Subnets map[string]Ranges `json:"subnets"` }       // key: API subnet key, e.g. "192.168.30.0_24"
type Ranges struct{ Static, Reservation *Range }                     // JSON "static_range", "reservation_range": "a.b.c.d-e.f.g.h"
type Range struct{ First, Last netip.Addr }
func ParseRange(s string) (Range, error)
func Decode(m *model.Model) (Doc, error)                             // missing → empty Doc
func Check(m *model.Model) ([]model.SemanticFinding, error)
```
Constants: `AdGuard = 192.168.10.6`, `Technitium = 192.168.10.10`, client VLANs `192.168.30.0/24`, `192.168.40.0/24`, suffix `"ads"`.

**Checks (IDs follow the core: `<check>:<subject>`, hosts as `Host(name)`):**
- Errors: `ns10-C2` (subject `Host(h) <kind>`; kinds and precedence exactly as dhcpres `_misplacement`: network, broadcast, gateway, static, pool, outside-range; plus gateway in any subnet), `ns10-C3` (pool vs static/reservation; static vs reservation), `ns10-range` (outside network excl. network/broadcast, or first > last), `ns10-orphan` (key not a subnet of the model).
- Warnings: `ns10-pair` (one per pair and kind: `ip`, `mac`, `cid`, `base-dns`, `ads-dns`), `ns10-twin-alone` (`Xads` without `X`), `ns10-dns` (non-standard server; invariant 9 on 30/40 unless conventional `ads` side).
- Host addresses: every fixed address of the host, checked separately. Gateway = first address of the effective `routers` (`semantic.Effective`). DNS = effective `domain-name-servers`; "sets" for the pair rule = the host's own option.

- [ ] **Step 1: Failing table test** `TestNS10Checks`, one case per row, built from small `dhcpd.conf` snippets (import via `model.Import` path the other semantic tests use), ranges set on `m.Profiles["ns10"]`:
  - host .160 in pool → `ns10-C2:Host(h) pool`; .5 → `static`; .1 (routers .1) → `gateway`; .0 → `network`; .255 → `broadcast`; .200 not in pool → `outside-range`; .30 → none.
  - VLAN 10 without ranges, host on the gateway → `ns10-C2 … gateway`.
  - pool overlapping reservation range → `ns10-C3`; static .2–.19 vs reservation .15–.150 → `ns10-C3`.
  - range .0–.10 → `ns10-range`; first > last → `ns10-range`; key `10.9.9.0_24` not in model → `ns10-orphan`.
  - pair `p` .41 MAC, `pads` .42 client ID + DNS .10 → nothing; `pads` on .43 → `ns10-pair … ip`; `p` sets DNS → `base-dns`; `pads` without DNS → `ads-dns`; `pads` without client ID → `cid`.
  - `zads` alone → `ns10-twin-alone`.
  - host on 30 with DNS .10.10 not an ads side → `ns10-dns`; DNS 8.8.8.8 anywhere → `ns10-dns`.
- [ ] **Step 2: Run, watch it fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `ns10: profile checks C2, C3, ranges, pairs, DNS (leg 9a)`

### Task 4: ns10 profile wiring, routes, effects, OpenAPI

**Files:**
- Create: `internal/profile/ns10/profile.go` (implements `profile.Profile`, `init()` registers `"ns10"`), `internal/profile/ns10/routes.go`
- Modify: `cmd/mooring-api/main.go` (blank import of `internal/profile/ns10`), `internal/api/openapi.json` (+ `openapi_test.go` expectations)
- Test: `internal/api/profile_ns10_test.go` (API package test importing ns10)

**Routes:** `GET /v1/profile/subnets` → `{"subnets": {key: {"static_range": …, "reservation_range": …}}}` (draft head); `GET /v1/profile/subnets/{net}` (404 when no entry); `PUT /v1/profile/subnets/{net}` body `{"static_range": "a-b"|null, "reservation_range": "a-b"|null}` (absent = null = unset; 400 `invalid_range`; 400 `invalid_key` for a malformed key — reuse the core subnet-key parser; 404 `not_found` when the model has no such subnet); `DELETE /v1/profile/subnets/{net}`. Keys canonicalised like core subnet keys. Effects: Subject `subnet <net>/<prefix>`, Key `static_range` / `reservation_range`, Kind added/changed/removed.

- [ ] **Step 1: Failing API tests** (server with `Profile: ns10`, ns10-like fixture with subnets 10/30/40, routers .1, pool .151–.253):
  - `TestNS10RangesPutGet`: PUT 30 ranges → 200, effects list `reservation_range` added; GET returns them; same PUT again → `changed: false`.
  - `TestNS10C2Refusal`: with ranges, POST host at .160 → 422 finding `ns10-C2`, kind pool.
  - `TestNS10RangeShrinkRefused`: hosts at .101 and .103; PUT reservation .20–.100 → 422 listing both hosts.
  - `TestNS10SubnetDeleteNeedsRanges`: DELETE subnet 40 alone → 422 `ns10-orphan`; batch [DELETE range, DELETE subnet] → 200.
  - `TestNS10PairWarnings`: delete a pair's base → warning `ns10-twin-alone`; remove the ads side's DNS option → warning `ns10-pair`.
  - `TestNS10PreExistingNotBlocking`: base already has a misplaced host; an unrelated write → 200, `pre_existing` lists it.
- [ ] **Step 2: Run, watch them fail.**
- [ ] **Step 3: Implement**; OpenAPI documents the routes with the note "present only with MOORING_PROFILE=ns10".
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `ns10: profile routes, effects, OpenAPI (leg 9a)`

### Task 5: Record-only deployment and restore

**Files:**
- Modify: `internal/store/ent/schema/deployment.go` (field `record_only` bool, default false), regenerate ent, `go generate ./internal/store` → `migrations/0006_*.sql`; `internal/store/store.go` (`Deployment.RecordOnly bool`), `internal/store/sqlite.go` (read/write it)
- Modify: `internal/draft/deploy.go` (`prepared.recordOnly`; `prepareDeploy`, `prepareRestore:279-293`, `install`)
- Modify: `internal/api/deployments.go` (view field `record_only`), `internal/api/openapi.json`
- Test: `internal/draft/deploy_test.go`, `internal/api/deployments_test.go`, `internal/store/migrate_test.go`

**Rules:** after the drift check in `begin`, if the target's `RenderedSHA256` equals the base revision's: record-only — no `d.Install`, row `Status applied`, `RecordOnly true`, no backup; then the same finish (Adopt for deploy, Rollback revision for restore). Restore: equal rendering **and** `ProfilesEqual` → `ErrAlreadyCurrent` (409, as today); equal rendering, profiles differ → record-only restore. A record-only deployment is restorable (status applied).

- [ ] **Step 1: Failing tests:**
  - `TestDeployRecordOnly`: draft with a profile-only change; fake helper records calls → no install/test/restart call; row applied, `RecordOnly`; draft emptied onto the revision.
  - `TestDeployRecordOnlyDriftFirst`: live file drifted → drift refusal as today, no row.
  - `TestRestoreRecordOnly`: restore a deployment whose revision differs only in profiles → record-only, rollback revision has the old profiles.
  - `TestRestoreAlreadyCurrentSameProfiles`: same rendering and profiles → 409 `already_current`.
  - `TestMigration0006`: migrating a 0005 database keeps rows, `record_only` false.
  - API: `GET /v1/deployments/{id}` shows `record_only: true`.
- [ ] **Step 2: Run, watch them fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Gate green** (includes the e2e against the local isc-dhcpd container where the gate runs it; add an e2e case if `internal/deploy` has an e2e harness: file mtime and dhcpd PID unchanged).
- [ ] **Step 5: Commit** `deploy: record-only deployment and restore (leg 9a)`

### Task 6: ns10 acceptance fixture, local check, docs

**Controller prep (before dispatch, not the implementer):** derive from the dhcpres archive the list of `hostNNN` that are pair bases / ads sides / the lone ads host (matched by fixed address against `testdata/conf/ns10-anon.conf`), and the expected finding counts per check; write both into the brief. Nothing else leaves `template/`.

**Files:**
- Create: `testdata/conf/ns10-anon-pairs.conf` (copy of `ns10-anon.conf` with the brief's renames `hostNNN` → `hostNNNads` for ads sides), `testdata/conf/ns10-anon-pairs.profile.json` (the §3.2 ranges for 30 and 40)
- Create: `internal/profile/ns10/acceptance_test.go` (`TestNS10Acceptance`: import the variant, set the profile JSON, `Check`; counts per check equal the brief's pinned counts; zero `ns10-C2`, `ns10-C3`, `ns10-range`, `ns10-orphan`)
- Create: `internal/profile/ns10/local_test.go` behind build tag `local` (`go test -tags local ./internal/profile/ns10 -run Local`): reads the newest `template/live/*.conf` that is not `.sanitized`, imports it, applies the §3.2 ranges, prints counts per check only, never values or names
- Modify: `deploy/README.md` §10 (upgrade note: from 9a on, model_version 2; a binary rollback after the first new revision needs the data backup), `docs/design/leg-09a-profile-checks.md` (§8 Results, filled by the controller at checkpoint)

- [ ] **Step 1: Failing acceptance test** with the pinned counts.
- [ ] **Step 2: Run, watch it fail** (variant missing).
- [ ] **Step 3: Create the variant and profile JSON; make it pass.**
- [ ] **Step 4: Gate green; controller runs the `local` test once and records the counts (counts only) in the leg notes.**
- [ ] **Step 5: Commit** `ns10: acceptance fixture and local check (leg 9a)`

## Order and review

T1 → T2 → T3 → T4 → T5 → T6 (T3 depends only on T1 and could run beside T2; kept serial to keep one implementer at a time). After each task: controller verify (gate + diff scan; T1, T2 and T5 full diff read: model storage and the deploy pipeline) and a sonnet reviewer for T2, T4 and T5. Final whole-branch review by a sonnet reviewer, then the checkpoint.
