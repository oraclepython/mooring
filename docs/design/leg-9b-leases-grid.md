# Leg 9b: leases mirror and the free-address grid

Status: **built and reviewed** (Dan approved the design 2026-12-05 and said "proceed with all the steps without interruption"); merge and deploy wait for Dan's go. Branch `leg/9b-leases-grid`.
Spec: [`2026-12-05-leases-and-grid-design.md`](2026-12-05-leases-and-grid-design.md). Plan: [`../plans/leg-9b-leases-grid.md`](../plans/leg-9b-leases-grid.md).

## 1. Scope

Leases parser; `leases` / `lease_history` / `lease_sync` tables and token scopes; `PUT /v1/leases` and reads; helper `status` socket; `mooring-leases` service; sync and grid endpoints; web grid and leases view; e2e. Out: reservation pairs (dropped), retiring pair-era checks (B-103).

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 9b-1 | No mockup round: the grid layout below is Claude's call, for Dan to correct after the build (Dan: no interruption) | Dan asked to proceed without interruption | a web follow-up |
| 9b-2 | Grid layout: 16 columns × 16 rows for a /24 (row label `.0`, `.16`, …), each cell the last octet; colours: network/broadcast grey, static-range unassigned light blue, reservation-range unassigned white with a dotted border (clickable), reserved green, leased blue, pool-free pale yellow, pending (draft-only reservation) green hatched; red outline for `clash`, orange for `abandoned`, a corner dot for `outside-range`; legend above; hover shows the detail (address, categories, host or client, ends); click on a reserved/leased cell opens its page/detail | readable at a glance on the subnet page | restyle |
| 9b-3 | Lease token created with `mooring-api token create -scope leases` | follows the existing token CLI | none |
| 9b-4 | Tasks 5 and 6 each split in two (5a watcher library, 5b binary/image/stack; 6a sync/grid API, 6b web) | one package area per brief, sized for sonnet | none |
| 9b-5 | The grid is drawn for /22 and smaller; larger subnets answer 422 `grid_too_large` instead of a summary | no subnet on ns10 is larger than /24; a summary view is a later item | a follow-up if a large subnet appears |
| 9b-6 | `on` event bodies in leases are kept as text, not parsed into the conf model | Mooring never executes them | a later parse if wanted |
| 9b-7 | Grid colours from the 10b palette: reserved ok-green, leased primary-blue tint, pool-free draft-yellow, unassigned plain (dotted border when clickable in the reservation range, chrome tint in the static range), network/broadcast muted; flags as outlines/hatch/dot | consistent with the console look | restyle |

## 3. Acceptance

`scripts/gate.sh --web` green; Go e2e (incl. the leases scenarios) green.

## 4. Progress

Done; see §5. Build ledger was `.superpowers/sdd/leg-9b-leases-grid/` (scratch).

## 5. Results

| Task | Commits | What |
| --- | --- | --- |
| 1 Leases parser | 5c183cb | `internal/leases`: every lease statement of 4.4.3-P1 as an object; IPv4 leases stored, the rest reported; ns10's real file: 61 leases, 0 findings |
| 2 Store and token scopes | 1e87a5b | `leases`, `lease_history`, `lease_sync` (migration 0008); `token create -scope leases`; a scoped token reaches only `PUT /v1/leases`, never a session |
| 3 API snapshots and reads | 5c824b7 | `PUT /v1/leases` (whole snapshots, per-binding identity, end states, truncated = no change, retention), `GET /v1/leases[/{id}\|/history]`, findings, subnet ids recomputed after deploy/restore/reconcile/start |
| 4 Helper status socket | 59ad96d | `status` op, lock-free; a status-only socket on volume `helper-status` that refuses every other op |
| 5a Watcher library | 8e1a172, 1295a3e | `internal/leasewatch`: inotify on the folder, debounce, safety net, start-loop hold, pinned-TLS pusher, read-now socket (fix round: no edited-while-stopped before a first push) |
| 5b Service and stack | 70bb89b | `cmd/mooring-leases`, image `mooring-leases`, third compose service (`/config` ro, status socket ro, no ports, no Docker socket), build.sh six lines, README §1/2/4/5/11 |
| 6a Sync and grid API | 5d870d2, 72e8b55 | `POST /v1/leases/sync`, `GET /v1/subnets/{id}/grid`, `L-stale`, `dhcpd` member (fix round: a subnet without profile ranges is clickable everywhere unassigned) |
| 6b Web | 9524c64 | address grid with legend and draft/deployed toggle, leases table and history, Read leases now, `/reservations/new?address=&parent=` prefilled (static-range warning), drift leases block |
| 7 End-to-end | 1671af2, 13ea1fb | `TestLeasesEndToEnd`: 8 scenarios on the real stack with ISC dhcpd |
| Review fixes | 1cde183, eebeb40, 25bc060 | heartbeat push each safety-net tick and `L-stale` after 12 min; helper ready = marker or 60 s running; status read again after the file read; sync errors → 503; `lease_sync` pruned (latest kept); 32 MiB snapshots; web client fallback and stale-answer guard |

Whole-branch review (sonnet): 2 important, 6 minor; security checks (scopes, status socket, pin, mounts, logging) clean; all fixed but one minor (deferred, §6).

## 6. Notes for later legs

- ns10 upgrade needs, with Dan's go: three images; `MOORING_API_PIN` in `.env` (compose refuses to start without it); the leases token in `.env.leases` (README §5, §11 "first upgrade to leg 9b").
- Deferred minors (backlog B-104..B-107): a truncated snapshot does not refresh `subnet_id`; no subnet-id recompute after live adopt/import (the next snapshot fixes it); stored `counts.pruned` is 0; `ia_*` underscore spellings unconfirmed; `listen()` duplicated between helper and leases; leased-cell click does not scroll; dark reserved tint is the `--ok-bg` token.
- Grids are drawn for /22 and smaller (9b-5); a summary view for larger subnets is a later item.
- Subagent habits: tests and code were written in one pass in Tasks 2, 3 and 6a (B-102 still open).

## 7. Decision log

1. 2026-12-05, Dan: reservation pairs dropped (AdGuard Home mechanism of his own instead); pair-era checks retired separately (B-103).
2. 2026-12-05, Dan: leases parsed fully (skip nothing), IPv4 stored, rest reported; a leases table that mirrors now and becomes the source of truth later; per-binding identity; history table with retention in a stack parameter, maintained by Mooring after each snapshot and at start; inotify watch; dhcpd health gate; separate `mooring-leases` service in the same stack, pushing whole snapshots through the API; on-demand read; two empty-cell states, click-to-reserve with the IP prefilled.
3. 2026-12-05, Dan: design approved; proceed through all steps without interruption.
4. 2026-12-05, Claude (Task 1): `on` event bodies kept as text (9b-6).
5. 2026-12-05, Claude (review): heartbeat push at every safety-net tick and `L-stale` after 12 min — a quiet healthy mirror must not alarm (cost: a snapshot every 5 min).
6. 2026-12-05, Claude (review): the helper counts dhcpd ready on its start marker or after 60 s running — rotated logs must not freeze the mirror silently (cost: a 60 s window assumed ready).
7. 2026-12-05, Claude (review): the leases service asks dhcpd's status again after reading the file and pushes only if unchanged and ready.
