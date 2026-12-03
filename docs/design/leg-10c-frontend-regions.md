# Leg 10c: core regions and the batch page

Status: planned 2026-12-03. Branch `leg/10c-frontend-regions`, stacked on
`leg/10b-frontend-shell` (not yet merged). Dan: continue with 10c after the
10b checkpoint; deploy 10a–10c to ns10 after 10c (B-079).
Spec: [`2026-12-03-frontend-design.md`](2026-12-03-frontend-design.md) §2,
§5.2–5.3, §6 (10c row). Plan:
[`../plans/leg-10c-frontend-regions.md`](../plans/leg-10c-frontend-regions.md).

## 1. Scope

- Backend: the batch answer documents the write fields (10b carry).
- The batch: a client-side queue of operations (`localStorage`), **Add to
  batch** on every form, the Batch page (reorder, remove, clear, Test batch =
  dry run, Stage batch = real batch, errors on the step).
- Region pages (list + full-page entity + create + delete, Apply to draft
  and Add to batch): reservations; subnets with their pools; keys (write-only
  secret) and zones; option spaces and option definitions; comments.
- Acceptance: e2e — a two-step batch (subnet + pool) tested then staged; a
  refused batch shows the error on its step; a reservation edited and
  deployed.
- Out of scope (10d): shared networks, groups, classes, failover peers,
  conditional/event blocks (the `…/blocks` routes), site profile, revisions,
  export. Free grid and reservation pairs after 9b.

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 10c-1 | The queue holds `{method, path, body}` exactly as the request would be sent alone (design §5.3); before a test the step shows method + path; after Test/Stage it shows the backend's `summary` | D1: the description comes from the backend | none |
| 10c-2 | Queue in `localStorage['mooring-batch']`; cleared after a successful Stage; a failed Stage keeps it | design §5.3 | none |
| 10c-3 | Options and statements editors (10b, callback-based) are reused for reservation, subnet and pool scopes; each scope page passes its own base path | one editor, many scopes | none |
| 10c-4 | Entity create forms are their own full page (`/reservations/new`, …), same field layout as the edit page | full-page editing (Dan) | none |
| 10c-5 | Key secret: a password-type field, empty on edit; empty = keep (omitted from the PATCH), as the API's write-only rule | D7, API rule | none |
| 10c-6 | Comments: one Comments page listing every comment (anchor, position, text, read-only flag), edit text, delete, add (anchor + position + text); no per-entity comment widgets in 10c | the comments API is global | per-entity widgets later if wanted |
| 10c-7 | Lists are plain tables with a client-side text filter over the rows the API returned (display filtering, not logic) | many hosts on ns10 | none |

## 3. Acceptance

- `scripts/gate.sh --web` green.
- `MOORING_E2E=1 go test ./deploy/e2e -run WebUI -count=1` passes with the
  new batch and reservation specs.

## 4. Progress

(Filled in during the leg.)

## 5. Results

(Filled in at the checkpoint.)
