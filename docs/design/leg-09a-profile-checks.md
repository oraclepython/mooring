# Leg 9a: site profile mechanism and the ns10 checks

Status: built 2026-12-03, awaiting Dan's review (design and plan approved by Dan 2026-12-03). Branch
`leg/9a-profile-checks` from main f711d2d. Plan:
`docs/plans/leg-09a-profile-checks.md`. Leg 9 was split by Dan on 2026-12-03: **9a** = the profile
mechanism, the ns10 ranges and the ns10 checks; **9b** = the helpers
(`POST /v1/profile/reservation-pairs`, the free-address grid).

## 1. Scope

dhcpres is no longer used for writes (leg 11, recorded in leg 12), so the
ns10 house rules it enforced (C2, the ns10 part of C3, the pair convention,
the VLAN 30/40 DNS rule) are no longer checked: any write through the API can
put a reservation in the static range or on the gateway, or break a pair,
without a word. That contradicts the rule that Mooring prevents or reports
what would otherwise go wrong silently. 9a puts those rules back, as a site
profile on top of the generic core (architecture §5.7), so the core stays
target-agnostic.

### Goals

- A profile mechanism: compiled-in Go code, selected by name in the API's
  configuration, with its own metadata stored in each revision, its own
  checks run with the core's L3 checks, and its own routes under
  `/v1/profile/…` that exist only while the profile is enabled.
- The `ns10` profile: per-subnet `static_range` and `reservation_range`;
  checks C2 and the ns10 part of C3 as blocking errors (baseline-relative,
  R24); the pair convention, a lone twin, and the DNS rules as warnings.
- Acceptance (architecture §13, leg 9 row): dhcpres's C2 / pair / twin
  behaviour reproduced on the ns10 fixture (§6).

### Non-goals (9a)

- `reservation-pairs` (create a pair, lowest free pair) and the free-address
  grid: leg 9b.
- Stored twin links and `link-twin` / `unlink-twin`: pairs are derived from
  names (§3.3).
- A plug-in mechanism or a second profile.
- Setting the ranges on ns10: that is a draft plus a deployment after 9a is
  merged and deployed, each with Dan's go (§7).

### Anti-goals

- ns10 names, addresses or rules leaking into the core packages
  (`internal/conf/...`, `internal/draft`, the core API routes).
- A range-only change restarting isc-dhcpd (§3.6).
- Existing problems on ns10 blocking unrelated writes (R24 holds for the
  profile's errors as for the core's).

### Approaches considered

| Approach | Trade-off | Chosen |
| --- | --- | --- |
| **A. Profile metadata in the revision document** (architecture §5.4, §5.7): drafted, diffed, deployed and restored with the model | History and restore stay consistent with the file; needs a model version bump and a record-only deployment for changes that do not change the file | **Yes** (architecture, Claude) |
| B. Profile metadata in its own store table, applied at once | Simpler, no deployment; but the draft's checks would see ranges the draft never changed, restore would not restore ranges, no history | No |
| C. Ranges as structured comments in `dhcpd.conf` | Survives a reconcile by itself; but couples site metadata to comment text and to the renderer | No |

Scope split (Dan, 2026-12-03): checks first (9a, deployable alone), helpers
after (9b).

## 2. Decisions

### Decision table (Claude's calls in the approved design; Dan may overrule)

| Decision | Cost if wrong |
| --- | --- |
| Profile data in the revision document, model_version 2 (A above) | Binary rollback needs the data backup (§2.7) |
| Pairs by name only, no stored links, no link-twin | A future pair not named `X`/`Xads` is not recognised as a pair |
| Profile errors baseline-relative; warnings shown every write | Pre-existing warnings repeat (§3.4) |
| Ranges deleted with their subnet by the caller, enforced by `ns10-orphan` | A subnet delete needs a batch with the range delete |
| Record-only deployment (and restore) when the target renders like the base | — |
| Profile errors never refuse reconcile or restore; reported and carried as pre-existing | A misplaced host from a hand edit is only reported, not blocked |
| Upgrade on read, rows never rewritten | — |
| Profile ops in the same batch and model as core ops | Larger core change than routes alone |
| AdGuard/Technitium addresses, VLANs 30/40 and the `ads` suffix are constants in the ns10 profile's Go code | Changing them needs a release (they are house rules, as in dhcpres) |
| Gateway check (part of C2) applies in every subnet, ranges set or not (dhcpres did the same) | — |

### Design (as built)

#### 2.1 The profile mechanism (core side, target-agnostic)

- A small interface in a new package `internal/profile` (name: builder's
  call), roughly: `Name() string`; `Check(m *model.Model, data
  json.RawMessage) ([]model.SemanticFinding, error)`; `Validate(data
  json.RawMessage) error` (L1/L2 of its own document); `Routes(...)` to
  register its `/v1/profile/…` handlers; `Effects(base, next)` texts for its
  metadata changes. A registry maps names to profiles.
- Configuration: `MOORING_PROFILE` (and `-profile`), empty = no profile.
  An unknown name refuses to start.
- **Storage:** the revision document gets an optional top-level object
  `profiles`, keyed by profile name, each value the profile's own JSON.
  The core stores and copies it, never interprets it. `model_version` goes
  from 1 to 2 with an **upgrade on read** (architecture §6.3): the store and
  `Model.UnmarshalJSON` accept versions 1 and 2; a version-1 document reads
  as version 2 with no `profiles`; new revisions are written as version 2;
  stored rows are never rewritten (no startup migration).
- **Not rendered:** `profiles` never reaches `dhcpd.conf`. The render
  self-check, the rendered SHA and **drift ignore it** (drift compares the
  live file with the base's rendering, and the file carries no profile data).
- **Diff and no-change:** `equiv.Diff` (or the no-change rule R16 next to
  it) must count a `profiles` change as a change, so a range-only write is
  not answered `changed: false`.
- **L3:** wherever the pipeline runs `semantic.Analyze` (`draft.go`,
  `l3.go` snapshot, `reconcile.go`), it also runs the enabled profile's
  `Check` and appends its findings. Errors block baseline-relatively through
  the existing `NewFindings` (R24); warnings go out with the core warnings.
  With no profile enabled, stored profile data is kept and not checked.
- **Import and reconcile:** a first import has no profile data. Reconcile
  builds the new revision from the live file and **carries the base's
  `profiles` over unchanged** (the file cannot hold them). Restore restores
  the revision's `profiles` with it.
- **Profile errors never refuse a reconcile or a restore.** Those adopt a
  file dhcpd already runs; refusing would leave drift that can only be fixed
  by hand. Their profile findings are reported in the response and become
  the new base's pre-existing findings (R24), so they are detected and
  reported, not silent. Only draft writes are refused on new profile errors.
- **Batch:** the profile also registers batch operations (an interface hook
  next to `Routes`). Profile data lives in the same `*model.Model` (field
  `Profiles`), so one batch can mix core and profile operations in a single
  `Apply` (needed for a subnet delete plus its ranges, §2.4 `ns10-orphan`);
  the change description and effects cover profile operations like core ones.
- **Everywhere core findings go, profile findings go too:** write responses,
  the draft view, the snapshot cache, import and reconcile reports.
- Profile findings use the existing `SemanticFinding` shape; IDs embed hosts
  in the same `Host(name)` form the core uses, so the rename mapping
  (`NewFindings`' `renames`) keeps a renamed host's pre-existing finding
  pre-existing.

#### 2.2 The ns10 profile document

```json
"profiles": {
  "ns10": {
    "subnets": {
      "192.168.30.0_24": {
        "static_range": "192.168.30.2-192.168.30.19",
        "reservation_range": "192.168.30.20-192.168.30.150"
      }
    }
  }
}
```

Keys are the API's subnet keys. Ranges are `first-last`, IPv4, either may be
absent. Values for ns10 today (from dhcpres's database, 2026-12-03): VLAN 30
and 40 static .2–.19, reservation .20–.150; VLAN 10 none.

#### 2.3 Pairs are derived from names

A host `X` and a host `Xads` (in any scope) form a pair; `X` is the base,
`Xads` the `ads` side. All 25 pairs in dhcpres follow this; none was linked
by hand. No link is stored, so no link can go stale. dhcpres's role fallback
(by client ID, then by address) is not needed. Names match exactly, as
stored. The two sides need not share a subnet or scope; if they don't, the
`n`/`n+1` rule simply reports them.

#### 2.4 Checks

Errors (block a write that introduces them, R24):

| Check | Fires when | Subject (ID) |
| --- | --- | --- |
| `ns10-C2` | A host's fixed address lies in a subnet with a `reservation_range` and outside it; kind = `network`, `broadcast`, `gateway`, `static`, `pool` or `outside-range` (dhcpres `_misplacement`, same precedence). Or, in any subnet, the address is the gateway (first address of the effective `routers`) | host + kind |
| `ns10-C3` | A pool range in a subnet overlaps that subnet's static or reservation range; or the subnet's static and reservation ranges overlap | pool range + range name, or subnet |
| `ns10-range` | A range is outside its network (network and broadcast excluded), or first > last | subnet + range name |
| `ns10-orphan` | The profile has ranges for a subnet key the model does not have (so deleting a subnet needs its ranges removed in the same batch) | subnet key |

Warnings (shown with every write, like the core's warnings):

| Check | Fires when |
| --- | --- |
| `ns10-pair` | A pair breaks the convention: addresses are not odd `n` and `n+1`; base has no MAC; `ads` side has no client ID; base sets `domain-name-servers` (should inherit); `ads` side's `domain-name-servers` is not 192.168.10.10. One finding per pair and problem |
| `ns10-twin-alone` | A host `Xads` exists without `X` (today: `xboxsdads`) |
| `ns10-dns` | A host's effective `domain-name-servers` lists a server that is neither AdGuard (192.168.10.6) nor Technitium (192.168.10.10); or a host on VLAN 30/40 does not get exactly AdGuard, unless it is the `ads` side of a pair with 192.168.10.10 (invariant 9). VLAN 30/40 = the host address lies in 192.168.30.0/24 or 192.168.40.0/24 (profile constants) |

A host with several fixed addresses is checked per address. The effective
`routers` and `domain-name-servers` come from `semantic.Effective`.

dhcpres warned about pair and DNS problems only when a plan introduced them;
Mooring shows every warning on every write (its existing rule). Known
pre-existing ones on ns10 (`xboxsdads`, a pair with reversed DNS) will show
each time. Cost: some noise; making warnings baseline-relative is a
separate, core-wide decision.

#### 2.5 Routes (only with `MOORING_PROFILE=ns10`)

- `GET /v1/profile` → `{ "name": "ns10" }` (and 404 `no_profile` without a
  profile).
- `GET /v1/profile/subnets` → every subnet key with its ranges (draft head;
  `?revision=` like other reads if the core reads offer it).
- `GET /v1/profile/subnets/{net}`, `PUT` (`If-Match`, body
  `{static_range, reservation_range}`, `null` or absent = unset),
  `DELETE`. 400 `invalid_key` / `invalid_range` (syntax), 404 for a subnet
  the draft does not have (PUT), 422 with findings for the checks above.
- The same operations are available in `POST /v1/batch`.
- Effects text for a range change: `subnet <net>: reservation range
  <old> → <new>` (and static).
- OpenAPI documents the routes, marked as present only with the profile.

#### 2.6 Deploying a change that does not change the file

A draft whose only changes are profile data renders the same bytes as the
live file. Today a deployment would still install the file and restart
isc-dhcpd. 9a adds a **record-only** deployment: when the target
revision's rendering is byte-identical to the **base's rendering** (not the
live bytes: a hand-formatted but equivalent live file must not force a
restart) and there is no drift (checked first, as today), the deployment
records the revision as the new base (status `applied`, a step
`record_only`), with no write, no `dhcpd -t`, no restart, no backup.
**Restore** takes the same path when the restored revision renders like the
base (today that case is 409 `already_current`; it becomes a record-only
restore when the `profiles` differ, and stays 409 when they are equal too). Cost if wrong: none for
dhcpd; a deployment row without file steps.

#### 2.7 Version and rollback

Once a version-2 revision is stored, an older binary (c1eb1ae) refuses the
database. Rolling the binary back after that means restoring the data
backup taken by the upgrade (`deploy/README.md` §10 already takes one).
The README's upgrade section says so.

## 3. Endpoints

Only with `MOORING_PROFILE=ns10` (else `/v1/profile` is 404 `no_profile`, and
`/v1/profile/...` batch ops are 422 `not_allowed_in_batch`):

- `GET /v1/profile` → `{"name": "ns10"}`.
- `GET /v1/profile/subnets`, `GET /v1/profile/subnets/{net}` (404 problem `not_found`, 400 `invalid_key`).
- `PUT /v1/profile/subnets/{net}` (`If-Match`; body `static_range`, `reservation_range`, null/absent = unset;
  400 `invalid_key` / `invalid_range` / `invalid_body`; 404 `not_found`; 409 `ambiguous`; 422 findings),
  `DELETE /v1/profile/subnets/{net}` (404 when no ranges). Both also as `POST /v1/draft/batch` operations.
- Effects: `subnet <net>/<prefix>`, key `static_range` / `reservation_range`, kind added/changed/removed.
- Every write and the draft view report the ns10 findings: errors `ns10-C2`, `ns10-C3`, `ns10-range`,
  `ns10-orphan` (block when new, R24); warnings `ns10-pair`, `ns10-twin-alone`, `ns10-dns`. One fixed
  message per kind (e.g. "fixed address lies in a pool range, outside the reservation range").
- Core, always: deployments gain `record_only` (`GET /v1/deployments[/{id}]`); a record-only deployment
  neither starts nor ends a DDNS window and its own DDNS count is "not counted: record-only".

## 4. Dan's answers (2026-12-03)

- Leg 9 split: 9a = profile mechanism + ns10 ranges and checks; 9b = `reservation-pairs` and the free grid.
- Design approved as written (including every call in §2's decision table); plan approved.
- Coding by sonnet subagents, reviewed by the controller.
- Final-review fix wave: first attempt stopped by Dan, partial edit discarded, restarted (option 1).

## 5. Results (built 2026-12-03)

| Task | Commits | Review |
| --- | --- | --- |
| T1 Model/store: `Profiles`, model_version 2, upgrade on read, R16 and reconcile carry | 0194de1 | controller, clean |
| T2 Profile mechanism: `internal/profile`, `Pipeline.analyze`/`ProfileEffects`, server write table, `RegisterProfile`, `MOORING_PROFILE` | 698e030 | sonnet: approved, minors only |
| T3 ns10 checks (pure) and `semantic.Places` | e74f724 | controller, clean |
| T4 ns10 registration, routes, effects, OpenAPI; problem documents for profile reads | 0eafc6f, fix 96d994d | sonnet: approved; 1 fix round (controller finding: one message per kind) |
| T5 Record-only deployment and restore, migration 0006 `record_only`, DDNS window | 44a4865 | sonnet: approved, minors only |
| T6 Acceptance fixture `ns10-anon-pairs.conf` + profile JSON, acceptance test, `local` live check, README §10 note | 08a16c7 | controller, clean |
| Final review (sonnet, whole branch): one Critical — restoring a version-1 revision installed the file, then could not record the rollback revision (copied model_version 1) | fix dbb2e9d | fixed: restore re-encodes the target as version 2 before installing; 6 tests on a version-1 history |

**Acceptance.** `TestNS10Acceptance` on the anonymised fixture with the `ads` suffixes restored (26
renamed host lines; dhcpres's archive holds exactly the fixture's 70 addresses) matches dhcpres's own rules
row for row: C2/C3/range/orphan 0; pair `mac` 10, `base-dns` 1, `ads-dns` 1, `ip` 0, `cid` 0; twin-alone 1;
DNS `vlan` 12, `nonstandard` 0; 25 pairs. The `local` check over the real live copy (counts only) gives the
same 25 warnings and no error. Gate green at dbb2e9d.

Not done as designed: the record-only e2e against a real dhcpd container (Ruling 5: the helper call log
and the file's ModTime give the same evidence; the gate has no deploy e2e harness).

## 6. Notes for later legs

- **Deploy 9a to ns10** (each step Dan's go, README §10): first start migrates to 0006; existing
  revisions stay version 1 and are read as 2; the first new revision makes a binary rollback need the
  data backup. Then optionally set `MOORING_PROFILE=ns10`, then one draft setting the VLAN 30/40 ranges
  (static .2–.19, reservation .20–.150) and a record-only deployment of it.
- **Warning noise:** Mooring shows every warning on every write (dhcpres showed only new ones). With the
  profile on, ns10's 25 pre-existing warnings (10 pair bases without MAC, 12 VLAN 30/40 hosts not on
  AdGuard only, …) repeat in every response. Backlog B-073 (Dan to decide: fix the data, accept, or
  make warnings baseline-relative core-wide).
- **9b** builds on: `ns10.Decode`, `Range.Contains`, `semantic.Places`, pairs by name, profile writes
  (a `reservation-pairs` POST can be a profile write whose edit adds two hosts).
- Deferred minors: B-074, B-075.

## 7. Decision log

1. Design §2, 2026-12-03, Claude → Dan (approved): profile data in the revision document, model_version 2 with upgrade on read; pairs by name only; profile errors baseline-relative, warnings on every write; `ns10-orphan` makes a subnet delete carry its range delete; record-only deployment and restore; ns10 constants in Go; gateway rule in every subnet; profile errors never refuse reconcile or restore; profile ops in the same batch and model as core ops.
2. Leg split, 2026-12-03, Dan: 9a checks, 9b helpers.
3. Plan pre-flight, 2026-12-03, Claude (Ruling 1): subnet key parsing moved to `model.ParseSubnetKey`/`CanonSubnetKey` so ns10 shares the key grammar.
4. T3, 2026-12-03, Claude (Ruling 2): exported `semantic.Places` so profile findings use the core's IDs and paths (the rename mapping keeps working).
5. T2 review, 2026-12-03, Claude (Ruling 3): a profile read answering non-200 is a problem document (404 `not_found`, 400 `invalid_key`).
6. T4, 2026-12-03, Claude (Ruling 4): ns10 may import `internal/draft` (for `*draft.Refusal`) and `internal/validate`, never `internal/api`.
7. T5, 2026-12-03, Claude (Ruling 5): record-only acceptance by helper call log and file ModTime, not a dhcpd-container e2e.
8. T5, 2026-12-03, Claude (Ruling 6): record-only deployments neither start nor end a DDNS window.
9. T4 fix round, 2026-12-03, Claude: one fixed message per finding kind, since the API finding view shows no ID or kind (dhcpres named the kind).
10. Final review, 2026-12-03, Claude: a restore stores the target re-encoded as the current model version (a version-1 row cannot be written); encoded before anything is installed.
