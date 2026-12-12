# Leg 16a: Retire the pair-era ns10 checks — notes

Status: done. Plan approved by Dan 2026-12-12 ("approved, proceed"); B-073 closes with this leg. Merged as PR #63 (main d5ea554), deployed to ns10 2026-12-12 16:32Z (backup data.bak-f9aee6b, compose.yml/.env.f9aee6b). After the deploy: validate `ok: true`, 0 findings; drift false, gate open; leases pushed (62).
Backlog: B-103, B-073. Candidate N2 in `docs/legs-index.md`.
Plan: `docs/plans/leg-16a-retire-pair-checks.md`. Branch
`leg/16a-retire-pair-checks` from main f66ac39.

## 1. Scope

Dan, 2026-12-05: retire the three checks of the ns10 profile that describe
the dropped reservation-pair / twin approach, as their own item (leg 9b
dropped the pairs; AdGuard buckets are a separate mechanism).

| Check | Kinds | What it said |
| --- | --- | --- |
| `ns10-pair` | `ip`, `mac`, `cid`, `base-dns`, `ads-dns` | host X and host X`ads` are not a proper pair |
| `ns10-twin-alone` | — | host X`ads` has no base host X |
| `ns10-dns` | `nonstandard`, `vlan` | a host is offered DNS other than AdGuard/Technitium, or a VLAN 30/40 host is not offered exactly AdGuard |

All three go completely, both kinds of `ns10-dns` included: the DNS rule
existed only to keep the pair's two sides on their two DNS servers.

What stays in the ns10 profile: `ns10-C2`, `ns10-C3`, `ns10-range`,
`ns10-orphan`, `ns10-profile-conflict` and the three DNS lifecycle checks
of leg 15a.

## 2. State on ns10 before the leg

`POST /v1/draft/validate` on 2026-12-12: `ok: true`, **0 findings**. The
leftover hosts that caused the warnings were removed with B-156, so
nothing visible changes on ns10 today. The leg stops the checks from coming
back on the next write that touches a VLAN 30/40 host or a name ending in
`ads`.

## 3. B-073 (warnings repeat on every write)

Every warning kind B-073 counted (pair bases without MAC, VLAN hosts not on
AdGuard only, base sets DNS, ads without Technitium, lone ads host) comes
from the three retired checks. B-073 closes with this leg. Making warnings
baseline-relative core-wide would be a new backlog item, only if Dan wants
it.

## 4. Rulings

- Remove the helpers and constants that only the retired checks use
  (`AdsSuffix`, `AdGuard`, `Technitium`, `ClientVLANs`, `msgPair`,
  `srcPair`, `srcDNS`, `byName`, `ownOption`, `hasHardware`, `exactly`,
  `u32`, `firstAddr`). No other package uses them. Cost if wrong: a later
  check writes them again.
- The old pair/twin/DNS cases in `TestNS10Checks` stay, expecting **no**
  finding: they prove the checks are gone. The API test
  `TestNS10PairWarnings` becomes `TestNS10NoPairWarnings` with the same two
  writes.
- `testdata/conf/ns10-anon-pairs.conf` stays: the DNS lifecycle acceptance
  counts use it. Its pair-count block in `TestNS10Acceptance` goes.

## 5. Delivery

One code PR (Dan says "merge"), then a deploy to ns10 behind Dan's go
(skill `mooring-deploy`). After the deploy: `POST /v1/draft/validate`
answers `ok: true` with no `ns10-pair`, `ns10-twin-alone` or `ns10-dns`
finding.
