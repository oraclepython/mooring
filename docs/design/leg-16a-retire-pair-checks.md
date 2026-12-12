# Leg 16a: Retire the pair-era ns10 checks — notes

Status: done. Plan approved by Dan 2026-12-12 ("approved, proceed").
Merged as PR #63 (main d5ea554), deployed to ns10 2026-12-12 16:32Z.
Backlog: B-103, B-073 (both done). Candidate N2; recorded in
`docs/03.legs-done/leg-16a-retire-pair-checks.md`.
Plan: `docs/plans/leg-16a-retire-pair-checks.md`. Branch
`leg/16a-retire-pair-checks` from main f66ac39.

## 1. Scope

Dan, 2026-12-05: retire the three checks of the ns10 profile that describe
the dropped reservation-pair / twin approach (leg 9b dropped the pairs;
AdGuard buckets are a separate mechanism).

| Check | Kinds | What it said |
| --- | --- | --- |
| `ns10-pair` | `ip`, `mac`, `cid`, `base-dns`, `ads-dns` | host X and host X`ads` are not a proper pair |
| `ns10-twin-alone` | — | host X`ads` has no base host X |
| `ns10-dns` | `nonstandard`, `vlan` | a host is offered DNS other than AdGuard/Technitium, or a VLAN 30/40 host is not offered exactly AdGuard |

What stays in the ns10 profile: `ns10-C2`, `ns10-C3`, `ns10-range`,
`ns10-orphan`, `ns10-profile-conflict` and the three DNS lifecycle checks
of leg 15a.

## 2. Decisions

- All three checks go completely, both kinds of `ns10-dns` included: the
  DNS rule existed only to keep the pair's two sides on their two DNS
  servers.
- B-073 (warnings repeat on every write) closes with this leg: every
  warning kind it counted came from the retired checks. Making warnings
  baseline-relative core-wide would be a new item, only if Dan wants it.
- Helpers and constants used only by the retired checks are removed
  (`AdsSuffix`, `AdGuard`, `Technitium`, `ClientVLANs`, `msgPair`,
  `srcPair`, `srcDNS`, `byName`, `ownOption`, `hasHardware`, `exactly`,
  `u32`, `firstAddr`, `firstOf`).
- The old pair/twin/DNS test cases stay, expecting no finding;
  `TestNS10PairWarnings` became `TestNS10NoPairWarnings`.
- `testdata/conf/ns10-anon-pairs.conf` stays (the DNS lifecycle counts use
  it); its pair-count block in `TestNS10Acceptance` went.

## 3. Endpoints

No endpoint changes. Writes and `POST /v1/draft/validate` no longer return
`ns10-pair`, `ns10-twin-alone` or `ns10-dns` findings.

## 4. Progress

Done; see §5.

## 5. Results

- Before the leg, ns10's draft already validated with 0 findings (the
  leftover hosts were removed with B-156), so nothing visible changed on
  ns10; the checks no longer come back on the next write touching a VLAN
  30/40 host or a name ending in `ads`.
- Task 1 (sonnet, one task): becd8f4, 212 lines removed in
  `internal/profile/ns10` plus one API test and the `mooring-api` skill
  example. Controller verify: gate green (the known flake B-154 failed once
  in the implementer's first gate run, green on rerun), diff read, grep
  clean. Backlog commit ccec3ed: B-103, B-073 done.
- Deploy (Dan's go, README §11): images d5ea554 (api c02b6aa74b83…, helper
  b47558a5529c…, leases e889ab21a70e…), backup `data.bak-f9aee6b`,
  `compose.yml.f9aee6b`, `.env.f9aee6b`. After: validate `ok: true`, 0
  findings; drift false, gate open; leases pushed (62).
- Dispatches: sonnet 1, opus 0. Review-fix rounds: T1: 0.

## 6. Notes for later legs

- The short SSH name `ns10` did not resolve from the laptop on 2026-12-12;
  `ns10.apps.homelab.org` works.
- `mooring-leases` has no healthcheck: `docker compose ps` shows `Up`, not
  `(healthy)`, for it.

## 7. Decision log

1. Plan, 2026-12-12, Dan: retire all three checks; B-073 closes with the
   leg ("approved, proceed").
2. Plan, 2026-12-12, Claude's call: remove the now-unused helpers; keep
   the old cases expecting no finding.
3. Merge, 2026-12-12, Dan: "merge" (PR #63). Deploy, 2026-12-12, Dan:
   "yes" (d5ea554 on ns10).
