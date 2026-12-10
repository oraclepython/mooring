# Leg 15c: change history — notes

Status: plan written 2026-12-10 (Dan: "plan leg 15c"); awaits Dan's approval.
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

Plan written; not started.

## 7. Decision log

1. Plan, 2026-12-10, Claude: rulings 15c-1..9 above.
