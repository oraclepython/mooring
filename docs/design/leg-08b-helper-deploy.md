# Leg 8b: restart helper and deployments

Status: built, awaiting Dan's review (plan approved by Dan 2026-11-29, §4 answers).
Branch: `leg/8b-helper-deploy`. Plan: `docs/plans/leg-08b-helper-deploy.md`.

## 1. Scope

Dan (2026-11-29): leg 8b before leg 7. Mooring deploys `dhcpd.conf` itself,
replacing the hand-run README §8 steps (`dhcpd -t`, backup, install,
restart, check, adopt). Architecture §9.1, §9.2, §9.3, §9.5 apply unless
this note says otherwise.

In this leg:

- `mooring-helper`: its own container, the only one with the Docker socket,
  three requests (`test`, `restart`, `wait-ready`) over a Unix socket (§9.2);
- `POST /v1/deployments`: lock, drift check, render, test, backup, install,
  restart, wait for dhcpd, record; on failure restore and report (§9.1);
- `GET /v1/deployments[/{id}]`;
- `POST /v1/draft/validate`: L4, `dhcpd -t` on the rendered draft without
  installing;
- `GET /v1/drift`: the live file against the last deployed revision;
- `POST /v1/deployments/{id}/restore` (§9.5);
- compose, README and end-to-end test against a local isc-dhcpd.

Later leg **8c** (Dan, 2026-11-29): `POST /v1/reconcile`
(§9.4, draft rebase), DDNS run-time feedback from dhcpd's log, audit-log
retention for the 401 flood.

## 2. Decisions

| Decision | Who |
| --- | --- |
| The API writes the config folder (test file, backup, temp file, rename); the helper only tests, restarts and waits. The config mount becomes `rw` for the API (§9.3) | Dan (2026-11-29), architecture §9.3 |
| Helper: `network_mode: none`, `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, mounts only `/var/run/docker.sock` and the shared `/run/mooring` volume; socket `helper.sock` mode 0660, group shared with the API (GID 1000) | Architecture §9.2 |
| Helper talks to the Docker Engine API over the socket with `net/http` (no `docker` CLI, no SDK dependency); endpoints `POST /containers/{id}/exec`, `POST /exec/{id}/start`, `GET /exec/{id}/json`, `POST /containers/{id}/restart`, `GET /containers/{id}/logs`, `GET /containers/{id}/json` | Claude's call |
| Target container, its config dir, the start marker `Server starting service.` (confirmed in ns10's log 2026-11-29) and timeouts come from the helper's environment, never from requests | Architecture §9.2 |
| `test` runs `dhcpd -t -4 -cf <dir>/<name>` by exec in the running isc-dhcpd; the name must match `^\.mooring-test-[0-9a-f]{16}\.conf$`; the API writes the test file (mode 0600) and always deletes it | Architecture §9.1 step 3, §4.3 |
| `wait-ready` succeeds on the start marker after `since`, and fails if the container is not running, is restarting, or its RestartCount grew | Claude's call (8a README lesson) |
| Drift check = 8a's live comparison: the live bytes equal the last deployed revision's rendering (`rendered_equal` on the base). A mismatch is 409 `drift` with the masked semantic diff; deployments stop, reads keep working | Architecture §9.4, 8a notes |
| Backups: `dhcpd.conf.mooring-<UTC stamp>-<last 8 hex of the deployment id>` next to the live file, same owner, group and mode (0640 on ns10), plus a copy in `/data/backups/` (0600). Never pruned (§12) | Architecture §9.1 step 4 |
| Install: temp file in the config folder with the live file's mode, fsync, rename over `dhcpd.conf`, fsync the folder | Architecture §9.1 step 5 (R23) |
| Restart wait default 30 s (`MOORING_RESTART_WAIT_S`); helper request timeout 60 s; one deployment at a time (409 `deployment_running`) | Claude's call |
| A deployment row: id (UUIDv7), revision id, status (`applied`, `failed`, `restored`, `restore_failed`, `interrupted`), rendered SHA-256, backup name, started/finished times, the first problem lines of dhcpd's output (secret-masked); migration 0004 | Claude's call |
| Adopt (8a) stays for installs made by hand; README §9 (manual install) is the fallback, §8 the deployment path | Claude's call |
| `restore_failed` (the backup could not be put back or dhcpd did not come up on it) is reported loudly: 500 `restore_failed` with both errors, a WARN log line, and the deployment row keeps the status, shown by `GET /v1/deployments[/{id}]` (`GET /v1/live` shows the live file against the base and head, not the deployment state) | Claude's call (silent-failure rule) |

## 3. Endpoints

Every write route (draft edits, reset, import, adopt, deploy, restore)
answers 409 `deployment_running` while a deployment or restore runs. A
missing `If-Match` is 428, a stale one 412. Problems of the deployment
routes carry `step`, `deployment_status`, `problems` (masked dhcpd lines),
`semantic_diff` (drift) and `deployment` (the row, once there is one).

- `POST /v1/deployments` (`If-Match`: draft head): runs §9.1. Success → 201
  with the deployment, `ETag` the deployed revision, `Location`; the draft's
  head becomes the base (8a's `Store.Adopt`), the draft is emptied.
  Refusals, nothing changed: 409 `not_imported`, `empty_draft`, `drift`
  (the live file is not the rendered base, with the masked semantic diff, or
  none when the live file does not parse) and `drift` with `step: read` (the
  live file changed between the check and the backup); 503 `live_unreadable`,
  `helper_unavailable` (no helper configured or the socket unreachable); 422
  `dhcpd_test_failed` with masked problem lines. Failures: 502
  `deploy_failed` with status `restored` (failed after the rename, the old
  file is back and dhcpd up on it); 502 `deploy_failed` with status `failed`
  for a helper failure before any change; 500 `deploy_failed` for any other
  step failure before any change; 500 `restore_failed` (both errors named);
  500 `deploy_unrecorded` with `step: adopt` (applied, dhcpd serves the new
  file, recording failed; `POST /v1/live/adopt` fixes it).
- `GET /v1/deployments` (`{"deployments": [...]}`, newest first),
  `GET /v1/deployments/{id}` (404 `not_found`).
- `POST /v1/draft/validate`: render + `dhcpd -t` via the helper, nothing
  installed, no `If-Match`. 200 `{ok: true, problems: []}`; a dhcpd refusal
  is 200 `{ok: false, problems}` (masked). 409 `not_imported`, 409
  `deployment_running` (it would queue behind the restart), 503
  `helper_unavailable`, 502 `deploy_failed` (`step: test`) for a helper
  failure.
- `GET /v1/drift`: `{drift, semantic_diff, live_sha256, deployed_sha256}`
  plus `parse_error` when the live file does not parse; 409 `not_imported`.
- `POST /v1/deployments/{id}/restore` (`If-Match`): `{id}` is an applied
  deployment or the import revision. Refusals: 409 `draft_not_empty`,
  409 `not_restorable` (the deployment is not `applied`), 409
  `already_current` (the revision is the base, or renders to the base's
  bytes: nothing installed, no restart), 404 `not_found`, and Deploy's
  (409 `drift`: a hand edit is never overwritten). Besides Deploy's
  failures, 500 `deploy_unrecorded` with `step: rollback` (applied, dhcpd
  serves the restored revision, the rollback revision was not recorded). It installs
  that revision's rendering through the same pipeline and answers the same;
  on success a new revision with cause `rollback` (a copy of the restored
  one) becomes base and head, the `ETag` is that new head, and the row's
  `revision_id` is the restored revision.

## 4. Dan's answers (2026-11-29)

1. **The API writes the config folder**; its `/config` mount becomes `rw`.
   The helper stays limited to `test`, `restart`, `wait-ready`.
2. **Leg 8c** takes reconcile, DDNS log feedback and audit retention.
3. **`dhcpd -t` by exec in the running isc-dhcpd**, with the test file
   briefly in the live folder (0600, deleted on every path).

## 5. Results

- **Built:** `mooring-helper` (`cmd/mooring-helper`, `internal/helperproto`:
  `test`, `restart`, `wait-ready`; SO_PEERCRED; Engine API over
  `net/http`), its image and compose service (`deploy/build.sh` prints four
  lines), the pipeline (`internal/deploy`, `internal/draft`: Deploy and
  Restore; statuses `applied`, `failed`, `restored`, `restore_failed`,
  `interrupted`; startup cleanup of leftovers and `interrupted` marking),
  and the routes of §3 (`internal/api/deployments.go`, OpenAPI).
- **End to end** (`MOORING_E2E=1 DOCKER_CONTEXT=default go test
  ./deploy/...`, local isc-dhcpd from the pinned image, compose.yml's two
  services, `MOORING_TARGET_STOP_S=2`): `TestEndToEndDeploy` passes in
  about 40 s. The helper's mounts are exactly `docker.sock` and `helper-run`;
  an import of the rendered fixture shows no drift; an empty draft validates
  and is refused with 409 `empty_draft`; validate leaves the folder alone;
  two deployments answer 201 `applied`, each leaving the live file as the
  rendering with its mode (0640), dhcpd restarted after the request and
  running on that file, the backup beside it with the live file's mode and
  the previous bytes plus a 0600 copy in `/data/backups`, no `.mooring-test-*`
  or `.mooring-tmp-*` file, an empty draft and `GET /v1/drift` false; a hand
  edit shows `drift: true` and the restore is refused with 409 `drift`,
  folder unchanged; the restore of the first deployment answers 201
  `applied`, the live file is its rendering, a `rollback` revision exists
  and three deployments are `applied`; the logs hold neither token nor
  secret. `TestEndToEnd` (8a's manual flow, now README §9) still passes.
- **Final review fixes:** a request the helper runs is never cancelled by
  its caller (`context.WithoutCancel`, bounded by the helper's timeout; a
  restart gets a fresh one), and the helper finishes running requests on
  SIGTERM; the helper refuses to start unless `MOORING_TARGET_STOP_S`
  (10 s when unset) + 10 s < `MOORING_HELPER_TIMEOUT_S`, and compose
  passes the stop value to the API too; on SIGTERM `serve` lets a running
  deployment finish within its budget (`stop_grace_period`: API 310 s, the
  worst case at the defaults; helper 80 s ≥ 60 + 2 + 10); `serve` holds an
  exclusive flock on `<data>/serve.lock`; validate is 409
  `deployment_running` during a deployment; a restore to identical bytes is
  409 `already_current`.
- **`dhcpd_test_failed` end to end: not driven.** Probing the pinned image
  found constructs dhcpd -t refuses (a range outside its subnet, overlapping
  pools, two hosts of one name, a bad subnet mask, an undeclared failover
  peer, `failover peer` or `ddns-update-style` in a host, an unknown key),
  but the API refuses every one of them first (semantic checks, `exists`,
  `not_allowed`, `invalid_statement`). The case stays covered by the Task 3
  and Task 4 tests with a fake helper.
- **Postman CLI 1.73** (`testdata/postman/mooring-8b.json`, local `serve`
  and `mooring-helper` binaries beside a local isc-dhcpd container, rendered
  `ns10-anon.conf` as the live file, throwaway token, `-k`): 25 requests,
  76 assertions, 0 failed: import, drift, validate, 428, 412, 409
  `empty_draft`, two deployments, 404s, 409 `draft_not_empty`, restore,
  the rollback revision. The logs held neither token nor secret; the
  instance, container and network were removed.
- **README:** §8 deploy (validate → diff → deploy, every answer), §8a
  restore, §9 manual fallback, §10 upgrade from 8a, §11/§12.
- **Task 4 review minors** (separate commit): validate's non-test error
  answer no longer carries a `deployment_status`; a startup WARN when the
  live file is set but no helper socket is; the deploy write deadline is
  extended after the cheap refusals.

## 6. Notes for later legs

- **8c (Dan, 2026-11-29):** `POST /v1/reconcile` (§9.4, draft rebase, so a
  drift can be resolved through the API instead of by hand), DDNS run-time
  feedback from dhcpd's log, audit-log retention for the 401 flood.
- A `deploy_unrecorded` after a **restore** is 500 `deploy_unrecorded` with
  `step: rollback` (`draft.ErrRollbackNotRecorded`): dhcpd serves the
  restored revision, the draft still points at the previous one, and
  `POST /v1/live/adopt` cannot fix it. The message says: do not deploy,
  check the store, then reconcile deliberately (8c) or restore again.
  Restoring the revision that is already the base is 409 `already_current`.
- dhcpd ignores SIGTERM, so each restart costs Docker's stop timeout
  (about 10 s) unless `MOORING_TARGET_STOP_S` is set; Dan picks the value
  for ns10.
- The first deployment on ns10 needs the live file in Mooring's layout
  (README §7's first install, adopted); a hand-written file is drift.
- No construct was found that the API accepts and dhcpd -t refuses; if one
  turns up, add it to the e2e as the `dhcpd_test_failed` case.
