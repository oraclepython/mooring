# Leg 8b: helper and deployments — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mooring deploys the draft to `dhcpd.conf` itself — test, back up, install, restart, verify, record, restore on failure — through a narrow helper container that alone holds the Docker socket.

**Architecture:** `cmd/mooring-helper` serves three JSON-line requests on a Unix socket and drives the Docker Engine API. `internal/deploy` runs the pipeline in the API: it writes the config folder (now `rw`) and calls the helper through `internal/helperproto`. New endpoints record deployments in a new store table.

**Tech Stack:** Go 1.27 standard library (`net/http` over a Unix socket for the Engine API), ent/SQLite, Docker Compose, the pinned `wastrachan/dhcpd` image.

**Spec:** `docs/design/leg-08b-helper-deploy.md` (binding), architecture `docs/design/2026-11-19-mooring-design.md` §9.1–§9.3, §9.5, §12; leg 8a notes §6.

## Global Constraints

- **Branch:** `leg/8b-helper-deploy`. Never commit to `main`. Do not push.
- **ns10 is never touched.** No `ssh`; Docker context `default` only (`DOCKER_CONTEXT=default` on every docker command).
- **Secrets:** never read `template/`. The TSIG secret and tokens never appear in a response, log line, audit row, problem detail, diff, helper output or deployment row; dhcpd output is masked before it leaves the helper and again in the API. Tests use `testdata/conf/ns10-anon.conf`.
- **Helper:** accepts only `test`, `restart`, `wait-ready`; anything else, or a `test` name not matching `^\.mooring-test-[0-9a-f]{16}\.conf$`, is refused without touching Docker. Target and timeouts come from its environment only.
- **Never a silent failure:** every pipeline step that fails ends in a recorded deployment status and a non-2xx answer naming the step; dhcpd is never left stopped or on an untested file without a `restore_failed` report.
- **Containers:** both `read_only: true`, `cap_drop: [ALL]`, `no-new-privileges`, user `1000:1000`; helper `network_mode: none`.
- **Code rules:** target-agnostic; every exported identifier has a doc comment; TDD with a behavioural RED.
- **Gate:** `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./...`; Tasks 2 and 6 also `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/...`.
- **Commits:** each message ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths.

## Review Focus

1. **dhcpd restarts but dies seconds later** (interface, lease file): `wait-ready` must fail on a stopped/restarting container or a grown RestartCount, and the pipeline must restore. Task 1 and Task 3 tests.
2. **The API crashes mid-deployment** (after rename, before restart): on start, a deployment row left `running` is reported (WARN + `GET /v1/deployments` shows `interrupted`) and the live file is compared with both revisions. Task 3 test.
3. **A test file or temp file is left in the live folder** after any failure. Every path removes it; a test asserts the folder listing is unchanged after each failure kind. Task 3.
4. **The helper socket is reachable by something other than the API** or accepts a crafted name (`../dhcpd.conf`, `.mooring-test-x.conf;rm`). Task 1 tests.
5. **Restore of a revision the live file has drifted from** is refused (409 `drift`), never overwrites a hand edit. Task 5 test.

---

### Task 1: `mooring-helper` and its protocol

**Files:**
- Create: `internal/helperproto/proto.go` (+ `_test.go`), `cmd/mooring-helper/main.go` (+ `_test.go`), `internal/helperproto/docker.go` (Engine API client) (+ `_test.go`)

**Interfaces:**
- Produces: `type Request struct{ Op, Name, Since string; TimeoutS int }`, `type Response struct{ OK bool; RC int; Output string; Time string }`; `func Call(ctx context.Context, socket string, req Request) (Response, error)` (one JSON line each way, one request per connection); `func Mask(s string) string` (secret masking of dhcpd output: any `secret` statement's value → `[REDACTED]`); helper env `MOORING_HELPER_SOCKET` (default `/run/mooring/helper.sock`), `MOORING_TARGET` (container name), `MOORING_TARGET_CONF_DIR` (`/config`), `MOORING_START_MARKER` (`Server starting service.`), `MOORING_HELPER_TIMEOUT_S` (60).

- [ ] **Step 1: Failing tests** against a fake Engine API (`httptest` server on a Unix socket): `TestTestOpRunsExec` (exec created with `["dhcpd","-t","-4","-cf","/config/.mooring-test-<hex>.conf"]`, rc and masked output returned); `TestRejectsBadNames` (table: `../dhcpd.conf`, `.mooring-test-x.conf`, `.mooring-test-0123456789abcdef.conf;x`, empty → refused, fake API never called); `TestRejectsUnknownOp`; `TestRestartReturnsTime`; `TestWaitReadyMarker` (marker after `since` → ok); `TestWaitReadyFailsOnRestartingOrCount` (State.Restarting true, or RestartCount grew → not ok, before the timeout); `TestWaitReadyTimeout`; `TestMaskSecret`; `TestSocketMode0660`; `TestOneRequestPerConnection`.
- [ ] **Step 2: Run** `go test ./internal/helperproto ./cmd/mooring-helper`. Expected: FAIL.
- [ ] **Step 3: Implement.** Serialise requests (one at a time); log one JSON line per request (op, ok, rc, duration — never output). Socket created with umask so it is 0660; group from the process GID.
- [ ] **Step 4: Run** the same. Expected: PASS. Gate.
- [ ] **Step 5: Commit** `helper: mooring-helper and its protocol (leg 8b)`.

### Task 2: Helper image and compose

**Files:**
- Modify: `deploy/Dockerfile` (a second final stage `helper`), `deploy/build.sh` (builds both: `mooring-api:<v>`, `mooring-helper:<v>`; prints both tags and IDs), `deploy/compose.yml`, `deploy/.env.example`, `deploy/e2e/image_test.go`, `deploy/e2e/compose_test.go`

**Interfaces:**
- Produces: service `mooring-helper` (image `mooring-helper:${MOORING_VERSION}`, `network_mode: none`, `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, user `1000:1000` with `group_add: ["${MOORING_DOCKER_GID:?}"]` so it can use the Docker socket while its own `helper.sock` belongs to GID 1000 (the API's group), mounts `/var/run/docker.sock` and volume `helper-run:/run/mooring`); `mooring-api` gains `helper-run:/run/mooring`, env `MOORING_HELPER_SOCKET=/run/mooring/helper.sock`, and `${MOORING_CONFIG_DIR}:/config` **rw**; new required var `MOORING_DOCKER_GID` (the host's docker group GID), `MOORING_TARGET` (`isc-dhcpd`).

- [ ] **Step 1: Failing tests** (gated): `TestHelperImage` (user 1000, no shell, `version` works); `TestComposeHelperHardened` (helper has no networks, read_only, cap_drop ALL, only the two mounts); `TestComposeAPIConfigRW` (replaces 8a's `:ro` assertion; API has no docker.sock); `TestComposeRequiresDockerGID`.
- [ ] **Step 2: Run** `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/... -run 'Helper|Compose'`. Expected: FAIL.
- [ ] **Step 3: Implement.** The ctxcheck allow-list is unchanged (still Go sources only).
- [ ] **Step 4: Run** the same. Expected: PASS. Gate.
- [ ] **Step 5: Commit** `deploy: helper image and compose (leg 8b)`.

### Task 3: Deployment pipeline and store

**Files:**
- Create: `internal/deploy/deploy.go` (+ `_test.go`), `internal/store/migrations/0004_deployments.sql`, ent schema `Deployment`
- Modify: `internal/store/store.go` and the ent implementation (+ tests), `internal/draft/draft.go` (a `Deploy` entry under the pipeline lock)

**Interfaces:**
- Consumes: `helperproto.Call`; `render.SelfCheck`; 8a's `Store.Adopt`, `ReadLiveFile`, the base comparison of `GET /v1/live`.
- Produces: `type Helper interface{ Test(ctx, name string) (helperproto.Response, error); Restart(ctx) (time.Time, error); WaitReady(ctx, since time.Time, timeout time.Duration) error }`; `type Deployer struct{ ConfigDir, LiveName, DataDir string; Helper Helper; RestartWait time.Duration }`; `func (p *Pipeline) Deploy(ctx context.Context, ifMatch string, d *deploy.Deployer) (store.Deployment, error)`; `Store.DeploymentCreate/Update/Get/List`; `store.Deployment{ID, RevisionID, Status, RenderedSHA256, Backup, Problems, Started, Finished}`; statuses `running`, `applied`, `failed`, `restored`, `restore_failed`, `interrupted`.

- [ ] **Step 1: Failing tests** with a fake Helper and a temp config dir:
  - `TestDeployApplied`: draft change → live file = render of head (same owner/mode as before), backup in config dir and `/data/backups`, draft empty, row `applied`, no test or temp file left.
  - `TestDeployTestFails`: helper test rc≠0 → 422-class error, live file and folder listing unchanged, row `failed`, problems masked.
  - `TestDeployRestartFailsRestores`: WaitReady fails → backup renamed back, restart + wait again, row `restored`, draft kept.
  - `TestDeployRestoreFails`: second WaitReady fails too → `restore_failed`, error names both steps.
  - `TestDeployDrift`: live edited by hand → 409 drift, nothing written.
  - `TestDeployOneAtATime`: a second Deploy while one runs → `deployment_running`.
  - `TestDeployInterruptedOnStart`: a `running` row at startup → marked `interrupted` and logged WARN.
  - `TestDeployNoSecretAnywhere`: secret absent from row, error, logs.
  - `TestMigrate0004KeepsData`.
- [ ] **Step 2: Run** `go test ./internal/deploy ./internal/store ./internal/draft -run 'Deploy|Migrate0004'`. Expected: FAIL.
- [ ] **Step 3: Implement** §9.1 in that order; the row is written `running` before the test file, updated at the end of every path (defer).
- [ ] **Step 4: Run** the same. Expected: PASS. Gate.
- [ ] **Step 5: Commit** `deploy: deployment pipeline and store (leg 8b)`.

### Task 4: Endpoints: deployments, validate, drift

**Files:**
- Create: `internal/api/deployments.go` (+ `_test.go`)
- Modify: `internal/api/server.go` (Config: `HelperSocket`, `RestartWait`), `internal/api/openapi.json`, `cmd/mooring-api/main.go` (wiring; startup interrupted-check)

**Interfaces:**
- Consumes: Task 3's `Pipeline.Deploy`, `Store.Deployment*`; a `helperproto`-backed `deploy.Helper`.
- Produces: routes in spec §3 (not batchable); problem codes `drift`, `deployment_running`, `empty_draft`, `dhcpd_test_failed`, `deploy_failed`, `restore_failed`, `helper_unavailable` (503 when the socket is missing).

- [ ] **Step 1: Failing tests** (fake helper on a temp Unix socket): one per route and per problem code; `If-Match` 428/412 on deployments; validate never writes the live folder; `GET /v1/drift` true after a hand edit; secret sweep extended to every new route.
- [ ] **Step 2–4:** run (FAIL), implement, run (PASS), gate.
- [ ] **Step 5: Commit** `api: deployments, validate, drift (leg 8b)`.

### Task 5: Restore

**Files:**
- Modify: `internal/api/deployments.go`, `internal/draft/draft.go`, `internal/store/*` (revision cause `rollback`, parent), `internal/api/openapi.json` (+ tests)

**Interfaces:**
- Produces: `POST /v1/deployments/{id}/restore` per spec §3 and architecture §9.5.

- [ ] **Step 1: Failing tests:** `TestRestoreReturnsToRevision` (after two deployments, restore the first → live = its render, new revision cause `rollback` with parent = current deployed); `TestRestoreNeedsEmptyDraft` (409); `TestRestoreRefusesDrift` (409 `drift`, nothing written); `TestRestoreImportRevision` (the import counts as a deployment).
- [ ] **Step 2–4:** run (FAIL), implement, run (PASS), gate.
- [ ] **Step 5: Commit** `api: restore a deployment (leg 8b)`.

### Task 6: End to end, README, close-out

**Files:**
- Modify: `deploy/e2e/e2e_test.go`, `deploy/e2e/compose.e2e.yaml`, `deploy/README.md`, `testdata/postman/` (new `mooring-8b.json`), `docs/design/leg-08b-helper-deploy.md` (§5, §6, Status)

- [ ] **Step 1: Failing test** `TestEndToEndDeploy` (gated), with API + helper + isc-dhcpd locally: import; add a reservation; `POST /v1/deployments` → 201 `applied`, dhcpd running with the new file, `GET /v1/drift` false; a draft whose rendering the pinned dhcpd refuses although L1–L3 accept it → 422 `dhcpd_test_failed`, live file and folder unchanged (find such a construct by probing the pinned image; if none exists, this case stays covered by the Task 3/4 tests with a fake helper, and the report says so); restore the first deployment → live = its render; logs hold no token or secret.
- [ ] **Step 2: README:** deployments replace §8 as the normal path (validate → diff → deploy; restore); §8 kept as the manual fallback; an "upgrade from 8a" section (stop, add `MOORING_DOCKER_GID`, `MOORING_TARGET`, mount becomes rw, both images loaded, `up -d`); every ns10 step needs Dan's go.
- [ ] **Step 3: Postman** against a local instance; record counts.
- [ ] **Step 4: Docs** §5 Results, §6 Notes (8c: reconcile, DDNS feedback, audit retention), Status "built, awaiting Dan's review".
- [ ] **Step 5: Full gate** + e2e. **Commit** `leg 8b: end to end, README, notes, status`. Stop.
