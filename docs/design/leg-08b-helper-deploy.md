# Leg 8b: restart helper and deployments

Status: planned, awaiting Dan's review.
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

Proposed for a later leg **8c** (Claude's call, §4.2): `POST /v1/reconcile`
(§9.4, draft rebase), DDNS run-time feedback from dhcpd's log, audit-log
retention for the 401 flood.

## 2. Decisions

| Decision | Who |
| --- | --- |
| The API writes the config folder (test file, backup, temp file, rename); the helper only tests, restarts and waits. The config mount becomes `rw` for the API (§9.3) | Architecture (Claude's call), §4.1 asks Dan to confirm |
| Helper: `network_mode: none`, `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, mounts only `/var/run/docker.sock` and the shared `/run/mooring` volume; socket `helper.sock` mode 0660, group shared with the API (GID 1000) | Architecture §9.2 |
| Helper talks to the Docker Engine API over the socket with `net/http` (no `docker` CLI, no SDK dependency); endpoints `POST /containers/{id}/exec`, `POST /exec/{id}/start`, `GET /exec/{id}/json`, `POST /containers/{id}/restart`, `GET /containers/{id}/logs`, `GET /containers/{id}/json` | Claude's call |
| Target container, its config dir, the start marker `Server starting service.` (confirmed in ns10's log 2026-11-29) and timeouts come from the helper's environment, never from requests | Architecture §9.2 |
| `test` runs `dhcpd -t -4 -cf <dir>/<name>` by exec in the running isc-dhcpd; the name must match `^\.mooring-test-[0-9a-f]{16}\.conf$`; the API writes the test file (mode 0600) and always deletes it | Architecture §9.1 step 3, §4.3 |
| `wait-ready` succeeds on the start marker after `since`, and fails if the container is not running, is restarting, or its RestartCount grew | Claude's call (8a README lesson) |
| Drift check = 8a's live comparison: the live bytes equal the last deployed revision's rendering (`rendered_equal` on the base). A mismatch is 409 `drift` with the masked semantic diff; deployments stop, reads keep working | Architecture §9.4, 8a notes |
| Backups: `dhcpd.conf.mooring-<UTC stamp>-<deployment id8>` next to the live file, same owner, group and mode (0640 on ns10), plus a copy in `/data/backups/` (0600). Never pruned (§12) | Architecture §9.1 step 4 |
| Install: temp file in the config folder with the live file's mode, fsync, rename over `dhcpd.conf`, fsync the folder | Architecture §9.1 step 5 (R23) |
| Restart wait default 30 s (`MOORING_RESTART_WAIT_S`); helper request timeout 60 s; one deployment at a time (409 `deployment_running`) | Claude's call |
| A deployment row: id (UUIDv7), revision id, status (`applied`, `failed`, `restored`, `restore_failed`), rendered SHA-256, backup name, started/finished times, the first problem lines of dhcpd's output (secret-masked); migration 0004 | Claude's call |
| Adopt (8a) stays for installs made by hand; README §8 becomes the fallback | Claude's call |
| `restore_failed` (the backup could not be put back or dhcpd did not come up on it) is reported loudly: 500 `restore_failed` with both errors, a WARN log line, and `GET /v1/live` shows the state | Claude's call (silent-failure rule) |

## 3. Endpoints

- `POST /v1/deployments` (`If-Match`: draft head): runs §9.1. Success → 201
  with the deployment; the draft's head becomes the base (8a's
  `Store.Adopt`), the draft is emptied. Refusals: 409 `drift`,
  `deployment_running`, `empty_draft`; 422 `dhcpd_test_failed` with masked
  problem lines (nothing changed); failure after install → 502 `deploy_failed`
  with status `restored` (or 500 `restore_failed`).
- `GET /v1/deployments`, `GET /v1/deployments/{id}`.
- `POST /v1/draft/validate`: render + `dhcpd -t` via the helper, nothing
  installed. 200 `{ok, problems}`.
- `GET /v1/drift`: `{drift: bool, semantic_diff, live_sha256, deployed_sha256}`.
- `POST /v1/deployments/{id}/restore` (`If-Match`): empty draft required
  (409 otherwise); re-renders that deployment's revision and runs the same
  pipeline; records a new revision with cause `rollback`.

## 4. Open for Dan

1. **Config mount `rw` for the API.** In 8a you chose read-only. Deploying
   needs a writer: the architecture's choice is the API (UID 1000, the
   folder's owner), so the helper stays limited to test/restart/wait.
   Alternative: keep the API read-only and give the helper an `install` op
   (the Docker-socket container would then also write files).
   Recommendation: API writes.
2. **Split 8b / 8c.** Reconcile, DDNS log feedback and audit retention in a
   separate leg 8c. Recommendation: yes.
3. **`dhcpd -t` by exec in the running isc-dhcpd** (test file briefly in the
   live folder, deleted in every case) rather than a throwaway container (no
   file in the live folder, but the helper would need to create containers).
   Recommendation: exec, as the architecture says.

## 5. Results

(Filled in by the last task.)

## 6. Notes for later legs

(Filled in by the last task.)
