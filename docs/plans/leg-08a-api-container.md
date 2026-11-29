# Leg 8a: API container — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run `mooring-api` as a hardened container beside the stock `isc-dhcpd` container, reading the live `dhcpd.conf` read-only, so Dan can import, edit drafts, install by hand and have Mooring record what he installed.

**Architecture:** The existing binary gains `version`, `healthcheck`, a data-dir check and a configured live-file path. Three endpoints read the live file (first import, live status, adopt). A multi-stage Dockerfile builds a static image on distroless; `deploy/compose.yml` runs it with the config folder `:ro`; an opt-in end-to-end test runs both containers locally.

**Tech Stack:** Go 1.27 (`net/http`, ent/SQLite store), Docker, Compose v2, distroless static, the pinned `wastrachan/dhcpd` image from `internal/conf/dhcpdtest`.

**Spec:** `docs/design/leg-08a-api-container.md` (binding), with architecture `docs/design/2026-11-19-mooring-design.md` §9.3, §11, §12.

## Global Constraints

- **Branch:** `leg/8a-api-container`. Never commit to `main`. Do not push.
- **ns10 is never touched.** No `ssh`, no `docker save`/`load` to another host, no Docker context other than `default`. The README documents delivery; no task runs it.
- **Secrets:** never read `template/`. The TSIG secret and tokens never appear in a response, log line, audit row, problem detail, diff, test output or image layer. Tests use `testdata/conf/ns10-anon.conf`. The one place the secret is written is the staged file of Task 3b (Dan's choice): mode 0600 in a 0700 dir inside the data volume.
- **Image:** UID:GID `1000:1000`; static binary (`CGO_ENABLED=0`, `-trimpath`); base `gcr.io/distroless/static-debian12` and builder `golang:1.27`, both pinned by `@sha256:` digest; tag `mooring-api:<git describe --tags --always --dirty>`; the build context holds only `go.mod`, `go.sum`, `cmd/`, `internal/`.
- **Container:** config folder mounted `:ro` at `/config`; data at `/data`; `read_only: true`, `cap_drop: [ALL]`, `security_opt: [no-new-privileges:true]`.
- **Errors:** problem+json as in leg 6a. A missing live-file setting is 404 `no_live_file`; an unreadable live file is 503 `live_unreadable`; never 500 for either.
- **Code rules:** target-agnostic (no ns10 names or paths in code; only in `.env.example` and the README); every exported identifier has a doc comment.
- **Gate:** `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./...`; Tasks 4–6 also `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/...`.
- **Commits:** each message ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths. TDD with a behavioural RED.

## Review Focus

1. **`template/` or a database reaching the image** through the build context. Task 4's `ctxcheck` stage fails the build if the tracked-files-only context (made by `deploy/context.sh`) holds any file outside the per-file allow-list.
2. **A Docker-created, root-owned data dir.** `serve` must exit non-zero naming the dir, not start and fail on first write. Task 1 test.
3. **The live file changes between `GET /v1/live` and adopt.** Adopt reads the file itself, under the pipeline lock, and the audit row carries the SHA-256 it read. Task 3 test.
4. **The mount is missing, empty or unreadable.** Live endpoints answer 404/503 with a clear code; `serve` still starts and warns. Task 2 tests.
5. **TLS hosts or bind address left unset.** Compose refuses to start (`${VAR:?}`), so a certificate never lacks ns10's address. Task 5 test.

---

### Task 1: Binary: version, healthcheck, data-dir check

**Files:**
- Modify: `cmd/mooring-api/main.go`, `cmd/mooring-api/main_test.go`
- Create: `internal/api/datadir.go`, `internal/api/datadir_test.go`

**Interfaces:**
- Produces: `var version = "dev"` in `main` (set by `-ldflags "-X main.version=…"`); subcommands `mooring-api version` (prints the version, one line) and `mooring-api healthcheck [-listen addr]` (GET `https://127.0.0.1:<port>/v1/health`, certificate not verified, 2 s timeout; exit 0 on 200, else exit 1 with one stderr line); `func CheckDataDir(dir string) (warnings []string, err error)` in `internal/api`.

- [ ] **Step 1: Failing tests** in `main_test.go`: `TestVersion` (`run(["version"])` prints `dev\n`); `TestHealthcheck` (against a `serve` started on `127.0.0.1:0` in a temp data dir → exit 0; against a closed port → non-nil error). In `datadir_test.go`: `TestCheckDataDirNotWritable` (dir mode 0500 → error naming the dir), `TestCheckDataDirWide` (mode 0755 → one warning naming the dir and "700"), `TestCheckDataDirOK` (0700 → no warning, no error).
- [ ] **Step 2: Run** `go test ./cmd/mooring-api ./internal/api -run 'Version|Healthcheck|CheckDataDir'`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** `CheckDataDir` creates and removes a temp file to prove writability. `serve` calls it before opening the store: error → exit non-zero; warnings → `log.Warn`. Usage string and the package doc list the new subcommands.
- [ ] **Step 4: Run** the same command. Expected: PASS. Then the gate.
- [ ] **Step 5: Commit** `mooring-api: version, healthcheck, data dir check (leg 8a)`.

### Task 2: Live file: configuration, first import, live status

**Files:**
- Modify: `internal/api/server.go` (`Config`, `LoadConfig`), `internal/api/import.go`, `internal/api/openapi.json`, `cmd/mooring-api/main.go`
- Create: `internal/api/live.go`, `internal/api/live_test.go`

**Interfaces:**
- Consumes: the import path of `handleImport` (refactor it to `importText(ctx, text string) …` shared by both routes).
- Produces: `Config.LiveFile string` (flag `-config`, env `MOORING_CONFIG`, default empty); `func (s *Server) readLive() ([]byte, error)` returning a `*draft.Refusal` (404 `no_live_file` / 503 `live_unreadable`, message names the path, never content); routes `POST /v1/import/live` and `GET /v1/live`; response type `liveView{SHA256 string; Size int; Base, Head liveCompare; RenderedEqual bool}` with `liveCompare{Equal bool; SemanticDiff []…}` reusing the masked semantic diff of `GET /v1/draft/diff`.

- [ ] **Step 1: Failing tests** in `live_test.go`:
  - `TestImportLive`: live file = ns10-anon → 201, then `GET /v1/export` equals a render of the same import; second call → 409 (store not empty).
  - `TestLiveNotConfigured`: `LiveFile == ""` → both routes 404 `no_live_file`.
  - `TestLiveUnreadable`: path missing, and path mode 0000 → 503 `live_unreadable`; message holds the path, not file text.
  - `TestLiveStatus`: after import, unchanged file → `base.equal` and `head.equal` true, `rendered_equal` true; after a draft PATCH → `head.equal` false with a non-empty diff, `base.equal` true; after the file is edited on disk → `base.equal` false.
  - `TestLiveStatusMasksSecret`: a file whose key secret differs from the base's → diff shows `[REDACTED]`, the secret string is absent from the body.
  - `TestServeWarnsLiveUnreadable` (in `main_test.go`): `serve` with `-config` on a missing path logs one warning and keeps serving.
- [ ] **Step 2: Run** `go test ./internal/api -run 'Live' ./cmd/mooring-api -run Live`. Expected: FAIL.
- [ ] **Step 3: Implement** in `live.go`; read with `os.ReadFile` subject to `MaxBody`; register both routes outside `writeRoutes` (import is not batchable, like `POST /v1/import`); `POST /v1/import/live` needs auth and is audited like import. Add both to `openapi.json` (the parity test must pass).
- [ ] **Step 4: Run** the same command. Expected: PASS. Then the gate.
- [ ] **Step 5: Commit** `api: live file, first import from it, live status (leg 8a)`.

### Task 3: Adopt a supervised install (spec §3; Dan: build it)

**Files:**
- Modify: `internal/store/store.go` (interface), the ent implementation and its tests, `internal/draft/draft.go`, `internal/api/live.go`, `internal/api/live_test.go`, `internal/api/openapi.json`

**Interfaces:**
- Consumes: `readLive` (Task 2); `render.Render`; `equiv.Diff`.
- Produces: `Store.Adopt(ctx context.Context, expectHead string) (Draft, error)`: in one transaction, `BaseID = HeadID`, changes cleared, revisions kept; stale `expectHead` → `ErrConflict` as `Commit`. `func (p *Pipeline) Adopt(ctx context.Context, ifMatch string, live []byte) (Result, error)` under the pipeline lock. Route `POST /v1/live/adopt`.

- [ ] **Step 1: Failing tests.** Store: `TestAdoptMovesBase` (after two commits, Adopt → `BaseID == HeadID`, `Changes` empty, `Revisions` unchanged in count), `TestAdoptStaleHead` (→ conflict). API (`live_test.go`):
  - `TestAdoptInstalled`: PATCH a draft change, write `GET /v1/export` bytes to the live file, adopt with `If-Match` head → 200; then `GET /v1/draft` has no changes and `GET /v1/live` shows `base.equal` true.
  - `TestAdoptNothingInstalled`: live equals base → 200 `"changed": false`, draft unchanged.
  - `TestAdoptReformatted`: live = export with one extra blank line → 409 `live_reformatted`.
  - `TestAdoptDrift`: live = a different valid file → 409 `live_drift` with a masked diff.
  - `TestAdoptPreconditions`: no `If-Match` → 428; stale → 412.
  - `TestAdoptAuditsSHA`: the audit row for an adopt carries the SHA-256 of the bytes read, and no file content.
- [ ] **Step 2: Run** `go test ./internal/store ./internal/api -run Adopt`. Expected: FAIL.
- [ ] **Step 3: Implement.** Decision order in `Pipeline.Adopt`: live bytes == `Render(head)` → `Store.Adopt`; else live ≡ base (semantic diff empty) → no-op; else live ≡ head semantically → 409 `live_reformatted`; else 409 `live_drift`. Document the route in `openapi.json`.
- [ ] **Step 4: Run** the same command. Expected: PASS. Then the gate.
- [ ] **Step 5: Commit** `api, store: adopt a supervised install (leg 8a)`.

### Task 3b: Render the installable file (Dan, 2026-11-29)

**Files:**
- Modify: `cmd/mooring-api/main.go`, `cmd/mooring-api/main_test.go`, `internal/api/live_test.go`, `internal/store/store_test.go`

**Interfaces:**
- Consumes: the store (`store.Open` on the data dir), `render.SelfCheck`, Task 3's adopt.
- Produces: `mooring-api render [-data dir] [-out path]`. Default `-out` is `<data>/staged/dhcpd.conf`. It renders the draft **head** through `render.SelfCheck`, creates the parent dir with mode 0700, and writes atomically (temp file in the same dir, then rename) with mode 0600. Stdout gets exactly two lines, the path and then `sha256:<hex>`; never content. An empty store gives an error ("nothing imported"). Logs go to stderr as JSON and never carry the content or the secret.

- [ ] **Step 1: Failing tests.**
  - `TestRenderWritesHead`: import a fixture, PATCH a change, `run(["render","-data",d])` → the file exists with mode 0600, its dir is 0700, its bytes equal `render.Render` of the head, stdout is exactly the two lines and the SHA matches the bytes.
  - `TestRenderThenAdopt`: copy the rendered file to the live path, `POST /v1/live/adopt` → 200 and the draft is empty. This is the supervised workflow in one test.
  - `TestRenderEmptyStore`: an empty store gives an error and writes no file.
  - `TestRenderNoSecretInOutput`: stdout and stderr hold neither the fixture's TSIG secret nor any file line.
  - Folded from the Task 3 review: `TestAdoptEmptyDraft` (head == base, live ≡ base → 200 `"changed": false`), the wrong "refused adopt" comment in `live_test.go`, and `TestMigrate0003KeepsAuditRows` (migrate to 0002, insert two audit rows, open so 0003 runs → rows, ids and values kept, `live_sha256` is `""`).
- [ ] **Step 2: Run** `go test ./cmd/mooring-api ./internal/api ./internal/store -run 'Render|AdoptEmptyDraft|Migrate0003'`. Expected: FAIL.
- [ ] **Step 3: Implement** the subcommand next to `token create`, with the usage string and package doc updated.
- [ ] **Step 4: Run** the same command. Expected: PASS. Then the gate.
- [ ] **Step 5: Commit** `mooring-api: render the installable file to the data volume (leg 8a)`.

### Task 4: Image

**Files:**
- Create: `deploy/Dockerfile`, `.dockerignore` (repo root, the build context), `deploy/build.sh`, `deploy/e2e/image_test.go` (package `e2e`, test files only)

**Interfaces:**
- Consumes: `version` and `healthcheck` (Task 1).
- Produces: image `mooring-api:<version>`; `deploy/build.sh` prints the tag and the image ID (`docker image inspect -f '{{.Id}}'`) as its last two lines and exits non-zero on a `-dirty` tree unless `MOORING_ALLOW_DIRTY=1`; Dockerfile stages `ctxcheck`, `build`, final; `ENTRYPOINT ["/mooring-api"]`, `CMD ["serve"]`, `USER 1000:1000`, `EXPOSE 8443`, `HEALTHCHECK CMD ["/mooring-api","healthcheck"]`, OCI labels `org.opencontainers.image.version` and `.revision`.

- [ ] **Step 1: Failing tests** (skipped unless `MOORING_E2E=1`): `TestBuildContextOnlySource` (`docker build --target ctxcheck` succeeds; it lists `/ctx` and fails unless the entries are exactly `cmd go.mod go.sum internal`); `TestImageVersionAndUser` (`docker run --rm <tag> version` prints the tag's version; `docker image inspect` shows `User == "1000:1000"`); `TestImageNoShell` (`docker run --rm --entrypoint /bin/sh <tag>` fails); `TestImageServesHealth` (run with a tmpfs `/data` owned 1000, `--read-only`, `--cap-drop ALL`; container becomes `healthy` within 30 s).
- [ ] **Step 2: Run** `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/... -run Image`. Expected: FAIL (no Dockerfile).
- [ ] **Step 3: Implement** the Dockerfile (pin both digests; record how they were chosen in a comment), `.dockerignore` (deny `*`, allow Go source; the context is tracked files only), `build.sh` (`set -euo pipefail`, builds from the repo root).
- [ ] **Step 4: Run** the same command. Expected: PASS. Without `MOORING_E2E`, `go test ./deploy/...` skips cleanly. Then the gate.
- [ ] **Step 5: Commit** `deploy: mooring-api image (leg 8a)`.

### Task 5: Compose and install guide

**Files:**
- Create: `deploy/compose.yml`, `deploy/.env.example`, `deploy/README.md`, `deploy/e2e/compose_test.go`

**Interfaces:**
- Consumes: the image tag from Task 4; Task 2's `MOORING_CONFIG`; Task 3's adopt.
- Produces: compose project `mooring`, service `mooring-api`, image `mooring-api:${MOORING_VERSION:?}`; env vars `MOORING_VERSION`, `MOORING_CONFIG_DIR`, `MOORING_DATA_DIR`, `MOORING_BIND`, `MOORING_PORT`, `MOORING_TLS_HOSTS` (all `:?` required); mounts `${MOORING_CONFIG_DIR}:/config:ro`, `${MOORING_DATA_DIR}:/data`; container env `MOORING_CONFIG=/config/dhcpd.conf`; port `${MOORING_BIND}:${MOORING_PORT}:8443`; logging json-file `max-size: 10m`, `max-file: "5"`.

- [ ] **Step 1: Failing tests** (skipped unless `MOORING_E2E=1`): `TestComposeConfigValid` (`docker compose --env-file .env.example config` exits 0 and the rendered config shows the `:ro` mount, `read_only: true`, `cap_drop: [ALL]`, user `1000:1000`); `TestComposeRequiresTLSHosts` (same with `MOORING_TLS_HOSTS` removed → non-zero, message names the variable); same for `MOORING_BIND` and `MOORING_PORT`.
- [ ] **Step 2: Run** `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/... -run Compose`. Expected: FAIL.
- [ ] **Step 3: Implement** the compose file and `.env.example` (ns10 values from spec §4, marked as examples: `MOORING_DATA_DIR=/dockerdata/mooring/data`, `MOORING_CONFIG_DIR=/dockerdata/data/isc-dhcp/config`, `MOORING_PORT=18443`; the README installs the compose file as `/dockerdata/mooring/compose.yml`). README sections, in order: what runs and what it can touch; build (`deploy/build.sh`, record tag + image ID); deliver (`docker save mooring-api:<v> | ssh <host> docker load`, check the image ID on the host); install (create `MOORING_DATA_DIR` as 1000:1000 mode 700, write `.env`, `docker compose up -d`, read the certificate fingerprint from the log); token (`docker compose run --rm mooring-api token create`); first import (`POST /v1/import/live`); supervised workflow (edit draft → `GET /v1/draft/diff` → `docker compose exec mooring-api /mooring-api render` → `dhcpd -t` on the staged file with the existing isc-dhcpd container → copy `<data>/staged/dhcpd.conf` over the live file by hand (keep a backup copy) → restart isc-dhcpd → `GET /v1/live` → `POST /v1/live/adopt`); the staged file holds the TSIG secret: mode 0600, delete or leave it in the 0700 data dir; document that the live file is read under the request body limit (`MaxBody`); upgrade; uninstall (data dir kept). Every ns10-touching step says it needs Dan's go.
- [ ] **Step 4: Run** the same command. Expected: PASS. Then the gate.
- [ ] **Step 5: Commit** `deploy: compose file and install guide (leg 8a)`.

### Task 6: End to end, Postman, close-out

**Files:**
- Create: `deploy/e2e/e2e_test.go`, `deploy/e2e/compose.e2e.yaml`, `testdata/postman/mooring-8a.json`
- Modify: `docs/design/leg-08a-api-container.md` (§5, §6, Status), `docs/design/2026-11-19-mooring-design.md` §13 table (leg 8 → 8a done here, 8b the rest; one line)

**Interfaces:**
- Consumes: everything above; `dhcpdtest.Image` for the dhcpd service.

- [ ] **Step 1: Failing test** `TestEndToEnd` (skipped unless `MOORING_E2E=1`), in a temp dir: config folder (owned by the test user, UID 1000 on the laptop) holding `ns10-anon.conf` plus `subnet 172.31.250.0 netmask 255.255.255.0 { }` as `dhcpd.conf`; `compose.e2e.yaml` adds an `isc-dhcpd` service (pinned image, the config folder read-write as on ns10) on a bridge network `172.31.250.0/24`, beside `compose.yml`'s `mooring-api`. Asserts, in order:
  1. both containers running, `mooring-api` healthy;
  2. `token create` via `docker compose run --rm` prints one token line;
  3. `POST /v1/import/live` → 201; `GET /v1/live` → all equal;
  4. a draft change (add a reservation), then `docker compose exec mooring-api /mooring-api render`, then the staged file copied from the data dir into the config folder **by the test, from the host**, then `docker compose restart isc-dhcpd` → still running after 10 s;
  5. `POST /v1/live/adopt` → 200; `GET /v1/live` → all equal; draft empty;
  6. `docker inspect` of `mooring-api` shows the `/config` mount with `RW: false`, and the live file's bytes and mode are unchanged by steps 3 and 5;
  7. `docker compose logs` contain neither the token nor the fixture's TSIG secret.
  Teardown (`down -v`) always runs. If dhcpd cannot run on a bridge network, the test stops at step 1 with a message saying so — the implementer reports it rather than weakening the step.
- [ ] **Step 2: Run** `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/... -run EndToEnd -v`. Expected: FAIL first (no compose.e2e.yaml), then PASS.
- [ ] **Step 3: Postman:** `mooring-8a.json` covers `import/live`, `live`, `live/adopt` against a local instance; run it (local only, `-k` for the self-signed certificate) and record the counts.
- [ ] **Step 4: Docs:** §5 Results (gate, e2e, Postman counts, image size and ID of the test build), §6 Notes for later legs (8b: helper, deployments write the config folder so the mount becomes `rw`, drift check reuses `GET /v1/live`), Status "built, awaiting Dan's review".
- [ ] **Step 5: Full gate** plus `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/...`. Expected: all PASS.
- [ ] **Step 6: Commit** `leg 8a: end to end, Postman, notes, status`. Stop.
