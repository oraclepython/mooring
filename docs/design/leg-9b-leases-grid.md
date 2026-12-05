# Leg 9b: leases mirror and the free-address grid

Status: **building** (Dan approved the design 2026-12-05 and said "proceed with all the steps without interruption"; merge and deploy still need his go). Branch `leg/9b-leases-grid`.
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

| Task | State |
| --- | --- |
| 1 Leases parser | — |
| 2 Store and token scopes | — |
| 3 API snapshots and reads | — |
| 4 Helper status socket | — |
| 5 mooring-leases service | — |
| 6 Sync, grid API and web | — |
| 7 End-to-end | — |

## 5. Results

## 6. Notes for later legs

## 7. Decision log

1. 2026-12-05, Dan: reservation pairs dropped (AdGuard Home mechanism of his own instead); pair-era checks retired separately (B-103).
2. 2026-12-05, Dan: leases parsed fully (skip nothing), IPv4 stored, rest reported; a leases table that mirrors now and becomes the source of truth later; per-binding identity; history table with retention in a stack parameter, maintained by Mooring after each snapshot and at start; inotify watch; dhcpd health gate; separate `mooring-leases` service in the same stack, pushing whole snapshots through the API; on-demand read; two empty-cell states, click-to-reserve with the IP prefilled.
3. 2026-12-05, Dan: design approved; proceed through all steps without interruption.
