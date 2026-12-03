# Leg 9a: site profile mechanism and the ns10 checks

Status: design, awaiting Dan's review (2026-12-03). Branch
`leg/9a-profile-checks` from main f711d2d. Plan:
`docs/plans/leg-09a-profile-checks.md` (written after this design is
approved). Leg 9 was split by Dan on 2026-12-03: **9a** = the profile
mechanism, the ns10 ranges and the ns10 checks; **9b** = the helpers
(`POST /v1/profile/reservation-pairs`, the free-address grid).

## 1. Intent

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

## 2. Approaches considered

| Approach | Trade-off | Chosen |
| --- | --- | --- |
| **A. Profile metadata in the revision document** (architecture §5.4, §5.7): drafted, diffed, deployed and restored with the model | History and restore stay consistent with the file; needs a model version bump and a record-only deployment for changes that do not change the file | **Yes** (architecture, Claude) |
| B. Profile metadata in its own store table, applied at once | Simpler, no deployment; but the draft's checks would see ranges the draft never changed, restore would not restore ranges, no history | No |
| C. Ranges as structured comments in `dhcpd.conf` | Survives a reconcile by itself; but couples site metadata to comment text and to the renderer | No |

Scope split (Dan, 2026-12-03): checks first (9a, deployable alone), helpers
after (9b).

## 3. Design

### 3.1 The profile mechanism (core side, target-agnostic)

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
  `Apply` (needed for a subnet delete plus its ranges, §3.4 `ns10-orphan`);
  the change description and effects cover profile operations like core ones.
- **Everywhere core findings go, profile findings go too:** write responses,
  the draft view, the snapshot cache, import and reconcile reports.
- Profile findings use the existing `SemanticFinding` shape; IDs embed hosts
  in the same `Host(name)` form the core uses, so the rename mapping
  (`NewFindings`' `renames`) keeps a renamed host's pre-existing finding
  pre-existing.

### 3.2 The ns10 profile document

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

### 3.3 Pairs are derived from names

A host `X` and a host `Xads` (in any scope) form a pair; `X` is the base,
`Xads` the `ads` side. All 25 pairs in dhcpres follow this; none was linked
by hand. No link is stored, so no link can go stale. dhcpres's role fallback
(by client ID, then by address) is not needed. Names match exactly, as
stored. The two sides need not share a subnet or scope; if they don't, the
`n`/`n+1` rule simply reports them.

### 3.4 Checks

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

### 3.5 Routes (only with `MOORING_PROFILE=ns10`)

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

### 3.6 Deploying a change that does not change the file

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

### 3.7 Version and rollback

Once a version-2 revision is stored, an older binary (c1eb1ae) refuses the
database. Rolling the binary back after that means restoring the data
backup taken by the upgrade (`deploy/README.md` §10 already takes one).
The README's upgrade section says so.

## 4. Decisions (Claude's calls; Dan may overrule)

| Decision | Cost if wrong |
| --- | --- |
| Profile data in the revision document, model_version 2 (A above) | Binary rollback needs the data backup (§3.7) |
| Pairs by name only, no stored links, no link-twin | A future pair not named `X`/`Xads` is not recognised as a pair |
| Profile errors baseline-relative; warnings shown every write | Pre-existing warnings repeat (§3.4) |
| Ranges deleted with their subnet by the caller, enforced by `ns10-orphan` | A subnet delete needs a batch with the range delete |
| Record-only deployment (and restore) when the target renders like the base | — |
| Profile errors never refuse reconcile or restore; reported and carried as pre-existing | A misplaced host from a hand edit is only reported, not blocked |
| Upgrade on read, rows never rewritten | — |
| Profile ops in the same batch and model as core ops | Larger core change than routes alone |
| AdGuard/Technitium addresses, VLANs 30/40 and the `ads` suffix are constants in the ns10 profile's Go code | Changing them needs a release (they are house rules, as in dhcpres) |
| Gateway check (part of C2) applies in every subnet, ranges set or not (dhcpres did the same) | — |

## 5. What is left to the builder

Package and type names; whether `Check` gets the decoded document or raw
JSON; exact finding ID strings (following the core's `ID` scheme); the
OpenAPI layout; where the upgrade function lives (next to `model_version`).

## 6. Acceptance

- `scripts/gate.sh` green.
- **Fixture:** the anonymised fixture renames every host to `hostNNN`, which
  loses the `ads` suffix pairs are found by. A **separate variant file**
  (`ns10-anon.conf` and its goldens stay untouched) keeps the suffix
  (`hostNNN` / `hostNNNads`) for the 25 pairs and the lone `ads` host, plus
  the ranges above as profile data. Expected findings are **pinned counts
  per check**, which the controller derives from dhcpres's own logic over
  its archived database (counts only, nothing else leaves `template/`) and
  writes into the plan. Test: import the variant with the ns10 profile; the
  counts match.
- Refusal tests reproducing dhcpres's documented examples: a host at .160 in
  the pool range → 422 `ns10-C2` (pool); a range shrink that leaves hosts
  outside → 422 listing them; a host on the gateway; deleting a pair's base
  → warning `ns10-twin-alone`; a pair whose `ads` side loses its DNS
  override → warning `ns10-pair`.
- Without `MOORING_PROFILE` every existing test passes unchanged and
  `/v1/profile/…` is 404.
- A record-only deployment against the local isc-dhcpd test container (never
  ns10): the file's mtime and dhcpd's PID are unchanged.
- A local-only check (not in CI) runs the profile over the real live copy in
  `template/live/` and prints counts only, never values.

## 7. After 9a

With Dan's go at each step: deploy to ns10 (README §10), then one draft that
sets the VLAN 30/40 ranges and a record-only deployment of it. Then 9b.
