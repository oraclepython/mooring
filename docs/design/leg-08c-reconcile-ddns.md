# Leg 8c: reconcile, DDNS feedback, audit retention

Status: built, awaiting Dan's review (2026-11-30). Planned 2026-11-30; Dan
asked to finish 8c and 7 while away, so the plan was executed without a
separate plan review. Every decision is logged in §7, as during leg 6b.
Branch: `leg/8c-reconcile-ddns`. Plan: `docs/plans/leg-08c-reconcile-ddns.md`.

## 1. Scope

From the architecture's leg 8 row and the 8b notes §6 (Dan, 2026-11-29):

- `POST /v1/reconcile`: take a hand edit on ns10 into Mooring as a new base
  revision, so drift is resolved through the API (architecture §9.4);
- drift redefined as a semantic difference (§2);
- DDNS run-time feedback: dhcpd's DDNS update failures read from its log via
  the helper and reported by the API (Dan, 2026-11-20);
- audit: no row per unauthenticated request (the 401 flood), and retention;
- the deferred 8b items: N1, N2, M2, M5, M7 and the disconnect
  regression test (8b notes, final review). M10 (hard-link restore) was
  built and reverted: a linked live file shares the backup's inode, so an
  in-place edit would change the backup; backups stay immutable copies.

## 2. Decisions (Claude's calls, Dan away; also in §7)

| Decision | Why | Cost if wrong |
| --- | --- | --- |
| **Drift = the live file is not semantically equal to the base** (`equiv.Diff` empty, comments included, and no secret change); a file that differs only in layout is not drift. Replaces 8b's byte comparison in `GET /v1/drift`, the deploy and restore checks | A hand-formatted but identical file (ns10's first import, or after reconcile) would otherwise be drift forever; nothing a person wrote is lost when Mooring re-renders an equivalent file | A layout-only hand change is overwritten by the next deployment (content kept) |
| **Reconcile needs an empty draft** (409 `draft_not_empty`: deploy or reset first). No rebase | Draft changes are stored without values, so they cannot be replayed onto a changed base; a 3-way model merge is a separate design | Pending work must be deployed or reset before reconciling |
| Reconcile imports the live file with the import rules (round trip, no new L3 errors relative to the base; secrets kept), records a revision with cause `reconcile`, parent = the base, makes it the base; no deployment, no restart. No drift → 200 `changed: false` | Architecture §9.4 | — |
| Reconcile also resolves 8b's `deploy_unrecorded` after a restore | The live file is the restored revision; reconcile records it | — |
| DDNS feedback: a new helper op `ddns-log` `{since}` returns only lines matching DDNS-failure patterns (masked, at most 200, `since` within 7 days). The API exposes `GET /v1/ddns?since=` (default: the last applied deployment's start) and adds a `ddns_failures` count to `GET /v1/deployments/{id}` for its window; computed on read, no background polling; a DDNS read never queues ahead of a deployment; a read that started just before one can delay its first step (the test) by at most 10 s | Failures happen at lease time, not at deploy time; stateless and bounded keeps the helper's boundary narrow | No push alerting (a later leg or the client) |
| Unauthenticated requests are not audited one row each; they are counted and written as one aggregate row per minute (`unauthenticated`, count, distinct remote count), and logged at most once a minute | A flood of 401s must not grow the DB without bound | Less detail per failed request |
| Audit retention: rows older than `MOORING_AUDIT_RETENTION_DAYS` (default 365, 0 = keep) are deleted at start and daily; revisions, deployments and backups are never pruned | Bounded growth; history that matters stays | Old audit rows are gone after a year |

## 3. Endpoints

- `POST /v1/reconcile` (`If-Match`: the draft head): 201 with the new
  revision; 200 `changed: false` when there is no drift; 409
  `draft_not_empty`, `deployment_running`; 422 `live_unparseable` or the
  import refusal; 404 `no_live_file`, 503 `live_unreadable`.
- `GET /v1/ddns?since=<RFC 3339>`: `{since, failures: [{time, line}],
  total, truncated, partial}` (masked; the newest 200 matches in time
  order; `total` counts all matches since `since`; `truncated` when total
  exceeds the lines shown or `partial`; `partial` when the helper's 10 s
  scan cap was hit, so total is a lower bound); 400 `bad_since`
  (malformed, future, older than 7 days less a minute), 409
  `deployment_running` or `helper_busy`, 502 `ddns_log_failed`, 503
  `helper_unavailable`. The default since older than the window is clamped
  to its start; `since` in the answer is the one used.
- The helper's `ddns-log` never queues: it try-acquires the one-at-a-time
  lock and is refused at once as busy (API: 409 `helper_busy`), so a read
  never queues ahead of a deployment; a read that started just before one
  can delay its first step (the test) by at most 10 s. Its scan has its
  own hard cap of 10 s; it keeps the newest 200 matching lines in a ring.
- `GET /v1/deployments/{id}?ddns=1` adds `ddns_failures` for the latest
  applied deployment only: the helper's total of matches since its start
  (`ddns_failures_truncated` when the scan cap was hit). Any other
  deployment, or one that cannot be counted, gets
  `ddns_failures_unavailable` with the reason (not applied, superseded, no
  helper, a deployment runs, started more than 7 days ago, helper failure)
  and no helper call. Without `?ddns=1` (and in the list) the helper is
  never called and no ddns field is shown.

## 5. Results

- **Semantic drift** (`live.SemanticallyEqual`): `GET /v1/drift`, the
  deployment and the restore checks use it; `GET /v1/drift` also shows
  `rendered_equal` (a byte comparison with the base's rendering). A hand
  edit of a `ddns-txt` (verbatim) line is drift; a re-indent is not.
- **`POST /v1/reconcile`**: needs an empty draft; records cause
  `reconcile` with the old base as parent; 201 with the masked semantic
  diff, 200 `changed: false` without drift; the live file is read under the
  pipeline lock; 422 `self_check` when the round trip fails.
- **DDNS feedback**: helper op `ddns-log` (try-lock, never queues: busy is
  409 `helper_busy`; 10 s scan cap with `partial`; the newest 200 masked
  lines plus `total`), `GET /v1/ddns`, and `?ddns=1` on
  `GET /v1/deployments/{id}` for the latest applied deployment only. The
  real failure line was captured in the e2e with a DHCP client container.
- **Audit**: 401s aggregated into one row per minute (migration 0005: count
  and distinct remotes), logged at most once a minute; retention
  `MOORING_AUDIT_RETENTION_DAYS` (default 365, 0 keeps), pruned in batches
  at start and daily with a 5 s bound per sweep and on the shutdown flush.
- **8b carries**: N1 (drain re-checks a deployment begun after the stop),
  N2 (the helper refuses requests queued after its listener closed), M2,
  M5 (`draft_unreadable`; `deploy_unrecorded` at step `record`), M7
  (`helper-run` read-only in the API), the client-disconnect regression
  test. M10 (hard-link restore) built and reverted (§1, §7).
- **Task 5**: `TestEndToEndReconcile` (deploy; a host added to the live
  file by hand on the host; drift true with the host in the masked diff;
  a deployment refused 409 `drift`; reconcile refused 409
  `draft_not_empty`, then after a reset 201 `changed: true`, no file or
  dhcpd change, drift false, a `reconcile` revision, a second reconcile 200
  `changed: false`; a further deployment keeps the reconciled host; a tab
  to four-space re-indent is not drift with `rendered_equal: false`; a
  comment change is drift). Tests for a failing row update after a restore
  (`deploy_unrecorded`, step `record`) and after a failed deployment (its
  own 422 or 502 answer plus the row line), checked RED by mutation.
- **Found in Task 5**: `compose.yml` did not pass
  `MOORING_AUDIT_RETENTION_DAYS` to the API, so setting it in `.env` did
  nothing. Now passed (optional, empty = default), in `.env.example`, with
  `TestComposeAuditRetentionOptional` (RED before the fix).
- **README** (`deploy/README.md`): §8b drift and reconcile (the semantic
  rule, what is ignored, reconcile steps and answers, audit and retention),
  §1 the drain and the helper's stopping refusal, §8's first-deployment
  prerequisite (a hand-written file that means the same is not drift),
  §10 upgrading from 8b (the old §10 is §10a).
- **Postman CLI 1.73** (`testdata/postman/mooring-8c.json`, local
  `mooring-api serve` and `mooring-helper` binaries beside a local
  isc-dhcpd container from the pinned image, the hand-written
  `ns10-anon.conf` plus a subnet as the live file, throwaway token, `-k`,
  `MOORING_TARGET_STOP_S=2`): folder 1, a host appended to the live file by
  hand, folder 2: 28 requests, 28 test scripts, 87 assertions, 0 failed.
  The logs held neither token nor secret nor a WARN or ERROR; processes,
  container, network and data were removed.

## 6. Notes for later legs

- **Leg 7** (stacked on 8c): the new regions' handlers go through the same
  pipeline, so drift, reconcile and deployments cover them with no change;
  their e2e can reuse `startE2E`, `deploy` and `drift` in `deploy/e2e`.
- Reconcile has no rebase: pending draft work must be deployed or reset
  first. A three-way model merge would be its own design.
- DDNS feedback is pull only (no alerting); a client or a later leg can
  poll `GET /v1/ddns`. Counts exist only for the latest applied deployment.
- `Server.AuditFailures` (audit rows that could not be written) is counted
  but exposed nowhere yet.
- A very large audit backlog may prune only partly per sweep (5 s bound);
  the next daily sweep continues.
- A reconciled hand layout stays on ns10 (`rendered_equal: false`) until
  the next deployment rewrites it in Mooring's layout, content kept.
- Still open from 8b: no construct found that the API accepts and
  dhcpd -t refuses (the `dhcpd_test_failed` e2e case); ns10's
  `MOORING_TARGET_STOP_S` is Dan's pick.
- The semantic drift rule now relies on the importer's and equiv's
  fidelity: a construct the importer normalised away but dhcpd honoured
  would be overwritten by the next deployment without a warning. Any
  importer or equiv gap is therefore a drift gap.
- Deferred (M3): a raw secret straddling the helper's 512-byte line cut
  could leave part of it uncut-masked; theoretical, because dhcpd does not
  log secrets.
- `fix/param-expressions` stays parked.

## 7. Decision log

1. The §2 decisions above, taken 2026-11-30 while Dan was away.
2. Tasks 1 and 3 ran in parallel (disjoint files), then 2, 4 and 5 in turn;
   reviews by subagents, decisions recorded in the ledger.
3. A DDNS read never queues ahead of a deployment (one that started just
   before can delay its first step, the test, by at most 10 s): `ddns-log` try-locks the helper
   and is refused at once when busy (409 `helper_busy`); its own 10 s scan
   cap returns the lines so far with `partial`, not a 502, once streaming began;
   a Docker that fails or hangs before streaming is a 502 `ddns_log_failed`.
4. The newest 200 matching lines, with `total`; `ddns_failures` only on
   `?ddns=1` and only for the latest applied deployment (others:
   `ddns_failures_unavailable` with the reason, no helper call). No
   `until` parameter, to keep the helper's request surface.
5. M10 (hard-link restore) reverted: the live file and the backup would
   share an inode, so an in-place hand edit would change the backup.
   Backups stay immutable copies; a restore on a full disk fails loudly.
6. Task 5: `MOORING_AUDIT_RETENTION_DAYS` added to `compose.yml` (API only)
   and `.env.example`; without it the variable could not reach the
   container.
7. Task 5: README §10 is now "Upgrading from leg 8b"; the 8a upgrade moved
   to §10a. §8's first-deployment prerequisite no longer requires the
   hand first install, since a hand-written file that means the same as the
   base is not drift; the empty-draft first install stays recommended for
   reviewing the layout change alone.
