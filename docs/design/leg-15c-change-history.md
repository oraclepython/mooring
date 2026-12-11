# Leg 15c: change history — notes

Status: plan approved 2026-12-10 (Dan: "approve 15c"); built 2026-12-10 on `leg/15c-change-history` (3d21072..7382dc9). Awaits Dan: PR / merge / ns10 upgrade (README §11 "Upgrade to leg 15c": migration 0012, rollback needs the data backup).
Design: `docs/design/2026-12-08-dns-lifecycle-design.md` §7, §13 #12 and #14.
Plan: `docs/plans/leg-15c-change-history.md`. Branch `leg/15c-change-history`
from main f0e15f5.

## 1. Scope

One history entry per entity for every applied change (deployment, restore,
reconciled hand edit), with before/after values, masked; search API; History
page and a History tab per reservation; restore a deleted or changed
reservation as a new draft change; 180-day retention; backfill of past
deployments. DNS actions and automatic actions are recorded by 15d/15e
through the same store (`by: automatic`, `actor: mooring`, `reason`).

## 2. Rulings (Claude's calls, plan 2026-12-10)

- 15c-1: **Source of before/after:** the previously applied model and the
  newly applied model, compared per Mooring id; field changes are the
  existing `equiv.Diff` changes attributed to the entity with the longest
  anchor-path prefix (design §7: "diff of the parent and new revision models
  at apply time", `equiv`-based).
- 15c-2: **Snapshots:** a host's snapshot is its reservation view (the GET
  body), so a restore can send it back through the normal write path; other
  kinds store the masked JSON of the model item.
- 15c-3: **When:** only when a revision becomes applied — a deployment
  `applied` (installed or record-only), an explicit restore, a reconcile
  (hand edit adopted). Failed, deployer-restored and interrupted rows record
  nothing; a reformatted-only adopt records nothing; the first import
  records nothing (it is the baseline).
- 15c-4: **Who:** the token id and `via` (bearer/session) of the request,
  carried in the request context into the pipeline; `mooring` for automatic
  actions (15d+).
- 15c-5: **A failed history write never fails a deployment** (the change is
  live): ERROR log plus a problem line on the deployment row (Dan's
  no-silent-failure rule).
- 15c-6: **Restore-as-draft is hosts only** in 15c (design §7 names the
  reservation); `deleted` re-creates with the same id (new id if taken),
  `changed` puts the before values back; `created` and other kinds answer
  422 `restore_unsupported`. Normal validation applies (§13 #12).
- 15c-7: **Backfill:** on first start with an empty history, entries are
  computed between consecutive applied deployments, actor unknown, reason
  "recorded before the change history existed (backfill)". Older renames and
  re-IPs (e.g. 2026-12-06) become searchable.
- 15c-8: **Retention:** 180 days (Dan, §13 #14), env
  `MOORING_HISTORY_DAYS` (30–3650), pruned with the DHCP events.
- 15c-9: **Search:** `q` matches name, any IP or MAC (substring,
  case-insensitive); `by` absent = all (Dan); cursor paging as
  `/v1/dhcp-events`.

## 3. Endpoints

`GET /v1/history`, `GET /v1/history/{id}`, `POST /v1/history/{id}/restore`
(plan, Global constraints).

## 4. Progress

Built; see §5. SDD ledger was `.superpowers/sdd/leg-15c-change-history/` (scratch).

## 5. Results

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1 | Store `history_entries`, migration 0012, `RecordHistory` (one tx), `ListHistory` (q/entity/by/cause/deployment/since/until, `(time,id)` cursor), `GetHistory`, `PruneHistory`, `HistoryEmpty` | 20cafdc | clean |
| 2 | `internal/history.Compute`: one entry per entity from two models; `equiv.Diff` changes attributed by longest anchor prefix; field changes for renamed/moved hosts (R5/R7); masked snapshots (hosts = reservation view, others `MarshalItemMasked`) | ef3bd9c, 03f8a40, 1dd5eb0 | 2 fix rounds (brief gaps), clean |
| 3 | `Pipeline.OnApplied` (deploy applied incl. record-only, restore, reconcile; never failed/restored/interrupted), `WithActor`/`ActorOf` from the request, problem line + ERROR on hook failure; reconcile answer `problems` | e057314 | clean |
| 3b | API hook (`recordHistory`, UUIDv7 ids, by `manual`), panic-safe hooks (R9), one-time backfill decided before the listener serves (R10) and limited to the retention window (R16); snapshot masking fix (`maskJSON`, longest first) | ce38bf5, 1dcf768 | 1 fix round, clean |
| 4a | `GET /v1/history`, `GET /v1/history/{id}` (404 `not_found`), codes `invalid_by/cause/since/until/range/cursor`, `next` "" at the end (R12); `MOORING_HISTORY_DAYS` (default 180, 30..3650), prune at start; compose, README §1 and §11 "Upgrade to leg 15c" | 6dd8aa6, e456d1a | clean |
| 4b | `POST /v1/history/{id}/restore`: delegates to POST/PATCH `/v1/reservations` (If-Match, validation, `id_taken` → new id + `new_id`), `restore_unsupported` (created, non-host, masked value R14, unnameable block parent R14), `entity_gone` | 854f7c7, 0938550 | 1 fix round, clean |
| 5 | Web: History page (sidebar after Events), `HistoryList` (search, by, cause, dates, paging, expand changes, Restore as draft via Confirm), reservation History tab; e2e `TestHistoryEndToEnd` | c49bef9 | clean |
| Final | Whole-branch review "with fixes": backfill honours retention (F1), restore network errors shown (F5), Load more uses the applied query (F6), tabs keep unsaved edits (F7), OpenAPI wording, minors | 7382dc9 | re-review: all addressed |

Verified by the controller on 7382dc9: `MOORING_DHCPD=1 scripts/gate.sh --web` green, `TestHistoryEndToEnd` green.

## 6. Notes for later legs

- 15d/15e record automatic actions through the same store: `By "automatic"`, `Actor "mooring"`, `Reason` set; add their causes to `GET /v1/history`'s `cause` check (today only deploy/restore/reconcile).
- A restore never brings back comments (R13, B-149); comments are written only through `/v1/comments`.
- A failed backfill is only logged at ERROR; no API flag says the old history is missing (B-150). A crash between a row becoming applied and the hook leaves a gap (B-150).
- `internal/history` uses `maskJSON` (literal secrets) for JSON snapshots: `deploy.Mask`'s keyword pattern breaks JSON.
- The gate's gen:api check compares against the git index: stage a regenerated `schema.d.ts`. The e2e image builds from committed files.

## 7. Decision log

1. Plan, 2026-12-10, Claude: rulings 15c-1..9 above.
2. Build, 2026-12-10, Dan: plan approved ("approve 15c").
3. Build, 2026-12-10, Claude: R1 Snapshot func only for hosts; R2 store limit 1..1000, API 1..500; R3 backfilled entries by `manual`; R4 ips stored as JSON text, `q` matches it with escaped LIKE.
4. Build, 2026-12-10, Claude: R5/R7 a host whose anchor path changed (rename or move) gets field changes from a diff of the two hosts under one name; R6 CarryIDs not carrying ids across a hand rename is fine (markers carry them); R8 non-host snapshots use `MarshalItemMasked`.
5. Build, 2026-12-10, Claude: R9 a panicking history hook is a hook error (problem line), never a crash; R10 the backfill decision is taken before the listener serves, cutoff at that time; R11 equal times order by rank then id; R16 the backfill computes only steps inside the retention window.
6. Build, 2026-12-10, Claude: R12 `next` is "" at the end, as `/v1/dhcp-events`; R13 restore never sends comments; R14 restore refuses a snapshot holding a masked value and a block parent it cannot name (`restore_unsupported`).
7. Build, 2026-12-10, Claude: R15 the final whole-branch review ran on sonnet (CLAUDE.md binds subagents to sonnet).
