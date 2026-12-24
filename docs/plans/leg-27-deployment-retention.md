# Leg 27: deployments pages, preserved copies, retention — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved by Dan 2026-12-24, including merging and deploying each slice; 27a in progress.

**Goal:** the Deployments list is paged, a deployment can be preserved outside every rule, and old deployments are removed by rule.

**Architecture:** paging moves into the store query. Preserved copies are a new package `internal/preserve` (files) plus a table and routes. Retention is a
pure selection function plus a sweep in the existing `RunAudit` loop, holding the pipeline's deploying flag.

**Tech stack:** Go, ent over SQLite, Svelte; no new dependency.

**Spec:** [`2026-12-24-deployment-retention-design.md`](../design/2026-12-24-deployment-retention-design.md); rulings in the [notes](../design/leg-27-deployment-retention.md).

Three slices, each its own branch, PR and ns10 deployment, in this order: 27a pages, 27b preserved copies, 27c retention. Briefs and ledger:
`.superpowers/sdd/leg-27-deployment-retention/`, written after approval.

## Global constraints

- Normal rule: older than 30 days, the newest 11 applied stay. Hard limit: older than 6 months, no minimum. Defaults active on upgrade.
- Retention never reads `preserved`, never touches the live file, and skips a `running` row.
- Preserved folder `<data>/preserved/<id>/` 0700, files 0600. No secret in any answer, log or notification; no download route.
- No new ticker: clean-up uses the `audit_prune_hours` tick plus signals.
- Tests first and seen red; `scripts/gate.sh` prints `gate: green`; an `openapi.json` change commits `schema.d.ts`.

## Review focus

- A page past the end after rows were removed shows the last page, not an empty list (task 1).
- The disk fills during Preserve: no folder, no row, a clear error (task 3).
- The same file name is recorded but the file was replaced by a link or directory: refused, the record stays (task 6).
- A deployment is requested during a clean-up: it answers 409 `deployment_running`, and works a moment later (task 7).
- The clock is wrong and far ahead at start: everything would be "older than 6 months". A sweep that would remove rows while the newest row is dated
  in the future, or while the clock is earlier than the newest row, does nothing and logs a Warn. A clock set far ahead cannot be told from real time;
  the preserved copies are the answer to that (task 6).

## Slice 27a: pages

- [x] **Task 1: paged list** (`internal/store/store.go`, `sqlite.go`; `internal/api/deployments.go`; web `operations/deployments/+page.svelte`, `routes/+page.svelte`)
  - Produces: `DeploymentPage(ctx, q string, limit, offset int) ([]Deployment, int, error)`, newest first, total after `q`; limit 0 = all. `q` keeps matching id,
    revision, status and backup, case-insensitively. `DeploymentList` stays for its other readers.
  - Web: `Pager`, `readQuery`/`writeQuery`, default size from `page_size`; the overview sends `limit=5`. An offset past the total goes to the last page.
  - Tests: 0, 1, 25, 26 rows; equal `started` ordered by id; `q` with a `%` matches literally; total with `q`; the request carries limit and offset; the
    URL restores the page; the overview asks for 5.
- [x] **Task 2: close 27a**: controller review, e2e (26 deployments, Next, reload), PR, deploy.

## Slice 27b: preserved copies

- [x] **Task 3: the copy** (new `internal/preserve/`; `internal/store` `SnapshotTo`)
  - Produces: `Create(ctx, dir string, in Input) (Manifest, error)`, `Verify(dir, id string) error`, `Remove(dir, id string) error`;
    `(*SQLite).SnapshotTo(ctx, path string) error` (`VACUUM INTO`).
  - Files: `deployment.json` (absent when there is none), `dhcpd.conf`, `dhcpd.leases`, `model.json`, `mooring.db`, `RESTORE.txt` (the design's table and the
    by-hand steps), `manifest.json` (SHA-256 and size of each, `leases_absent`). Built in `.tmp-<id>`, fsynced, renamed; leftovers removed at start.
  - Tests: every file and mode; the snapshot opens and holds the same rows; a write failure at each file leaves nothing; a changed byte, a missing and an
    extra file fail `Verify`; `Remove` refuses an id that is not a UUID.
- [x] **Task 4: store, routes, restore** (migration 0020 `preserved`; new `internal/api/preserved.go`; `internal/draft/deploy.go`)
  - Row: `id`, `created`, `note` (1 to 200 characters), `revision_id`, `deployment_id` (may be empty), `rendered_sha256`, `size`.
  - `GET /v1/preserved` (paged, with `intact`), `GET /v1/preserved/{id}`, `POST /v1/preserved` `{note}` 201, `DELETE /v1/preserved/{id}` 204,
    `POST /v1/preserved/{id}/restore` with `If-Match`, blocking and asynchronous like a deployment's.
  - Create refuses with 409 `deployment_running` or 409 `drift`; it holds the pipeline's deploying flag. Delete removes the row last.
  - Produces: `BeginRestorePreserved(ctx, ifMatch, revisionID, what string, d *deploy.Deployer) (*Run, error)`, sharing all of `prepareRestore` after the lookup.
    A copy that fails `Verify` still restores from the stored revision; the answer carries a warning.
  - `moor.sh` gates restore and delete behind `--go`.
  - Tests: each refusal; a restore after the original row is deleted; already current; a revision of an older model version; no secret in any answer; two
    creates at once: one 409.
- [x] **Task 5: web, guide, close 27b** (`operations/deployments/+page.svelte`, new `PreservedList.svelte`; `deploy/README.md` new §8a part and "Upgrade to leg 27b")
  - "Preserve current deployment" with a note; the Preserved section above the list; the Restore dialog shows the reminder table; Delete asks for the note to be typed.
  - README: the reminder table; by-hand leases (stop dhcpd, copy, owner and mode, start) and by-hand full recovery.
  - Tests: component tests; e2e preserve, change, deploy, restore; both by-hand procedures run once against the local dhcpd, never ns10.
  - Review, PR, deploy with a data backup (migration 0020). Then preserve the current ns10 state and check the copy, and go on to 27c without a pause (Dan, 2026-12-24).

## Slice 27c: retention

- [ ] **Task 6: selection and removal** (new `internal/deploy/retention.go`; `internal/store` `DeploymentDelete(ctx, id string) error`)
  - Produces: `Policy{Days, Keep, MaxMonths int}`; `Expired(list []store.Deployment, p Policy, now time.Time) []store.Deployment` (pure);
    `RemoveBackups(d *Deployer, dep store.Deployment) error`: both files, name checked (ruling 4), regular files only, missing is fine, folders fsynced.
  - Tests: 30 days exactly stays, one second more goes; 11 applied stay at 31 days, the 12th goes; failed rows between them are not counted; 6 months takes
    all 11; `running` never; 0 switches each rule off; both clock cases; a foreign name, a path with `/`, a link and a directory are refused.
- [ ] **Task 7: settings, sweep, preview** (migration 0021; `internal/api/mooring_settings.go`, `audit_agg.go`, new `deployment_retention.go`; `internal/draft` `Exclusive`)
  - Settings `deployment_days` 30 (0 to 3650), `deployment_keep` 10 (0 to 1000), `deployment_max_months` 6 (0 to 120). No environment variables.
  - Produces: `(*Pipeline).Exclusive(f func()) bool`: false when an operation runs; otherwise holds the deploying flag without firing the deploy hooks.
  - Sweep at start, on the `audit_prune_hours` tick, on `OnDeployEnd`, on a settings change. Files first, then the row. One Info line per removal. A failure
    logs an Error and `notifyDaily` type `deployment-retention-failed`, severity `warning`; the sweep goes on with the next.
  - `GET /v1/deployments/retention?days=&keep=&max_months=` answers `{"would_remove": n}`; it removes nothing. Without parameters it uses
    the saved rules.
  - `POST /v1/deployments/cleanup` runs the same sweep now, with the saved rules only: a body or a query parameter is 400. It answers 200
    `{"removed": n, "failed": [{"id", "reason"}]}`, or 409 `deployment_running`. Audited like every write; `moor.sh` gates it behind `--go`.
  - Tests: each trigger, the route included; the route and the schedule remove the same rows; two clean-ups at once: one 409; skipped while deploying, then run at its end; undeletable file keeps the row and notifies once a day; neighbours in the config
    folder and `preserved/` unchanged; history entries stay, and no history gap is reported for a removed deployment.
- [ ] **Task 8: web and close 27c** (settings Retention section; `HistoryList.svelte`; `operations/deployments/[id]/+page.svelte`)
  - The three fields; saving a change that removes something asks first, with the count.
  - **Clean up now** on the Deployments page: reads the preview, confirms with the count ("Nothing to clean up" at 0), runs it, shows removed and failed, and
    reloads the list and its page. Disabled while a deployment runs.
  - A link to a removed deployment opens a page that says
    "Removed by retention, or never existed" instead of an error.
  - One sonnet review over the slice, full e2e, PR, deploy with a data backup. Before: the preview on ns10 equals the count worked out from the list. After:
    healthy, drift false, dhcpd not restarted, and the log's removals match the preview.

## Risks

- **Deleting the wrong file** is the costliest mistake: the controller reads tasks 3, 6 and 7 in full.
- **Rollback:** 27b and 27c need the data backup taken before the upgrade (migrations). Removed deployments do not come back except from it.
