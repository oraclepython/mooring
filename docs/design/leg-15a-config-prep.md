# Leg 15a: config prep — notes

Status: plan written 2026-12-08; Dan approved writing it ("write, approved").
Branch `leg/15a-config-prep` from main a7ae16d. Plan:
`docs/plans/leg-15a-config-prep.md`. Design:
`docs/design/2026-12-08-dns-lifecycle-design.md` (§8, §9).

## 1. Scope

- Mooring must carry `ddns-hostname = concat("dyn-", …);` (D7). It cannot
  today: import refuses `keyword = expression` (`L2-args`), the gap recorded
  in the parked `fix/param-expressions` (catalogue part done; model part at
  RED). Task 1 resumes it.
- Reservations: `ddns_hostname` defaults to the name, follows a rename when
  equal, refused when empty (§8.3, §13 #6).
- ns10 warnings for what is still missing; Dan then deploys the config.

## 2. Rulings (Claude's calls)

- 15a-1: the three new findings are Warnings, never Errors, so the live file
  always imports. Cost if wrong: a missing `ddns-hostname` is not refused on
  import (the API still refuses it on writes).
- 15a-2: B-116, B-121, B-125 ride along in 15b instead of 15a, to keep 15a
  to config prep.
- 15a-3: an expression-valued `ddns-hostname` is read-only through the
  reservation field; it is edited as a statement.

## 3. Ledger

`.superpowers/sdd/leg-15a-config-prep/progress.md` (scratch).
