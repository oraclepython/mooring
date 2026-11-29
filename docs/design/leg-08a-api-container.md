# Leg 8a: the API container beside isc-dhcpd

Status: built, awaiting Dan's review (2026-11-29).
Branch: `leg/8a-api-container`. Plan: `docs/plans/leg-08a-api-container.md`.

## 1. Scope

Dan (2026-11-21): get Mooring running next to isc-dhcpd so he can start
using it, before legs 7 and 8. Pulled forward from leg 8 (images and compose
files); the rest of leg 8 (helper, deployments, restore, reconcile, DDNS
feedback) stays leg 8, renamed 8b. Deployment to ns10's `dhcpd.conf` stays
**supervised**: Dan installs files by hand.

In this leg:

- the `mooring-api` image: static binary, runs as UID:GID 1000:1000;
- a compose file in `deploy/` that runs it beside the stock `isc-dhcpd`
  container, with the dhcpd config folder mounted **read-only** and a data
  volume (Dan);
- token, TLS and the first import from the mounted live file;
- a read-only view of the live file: is it what Mooring last recorded, and
  does it match the draft;
- recording a supervised install ("adopt"), so Mooring's history follows ns10
  (Claude's recommendation, §4);
- `deploy/README.md`: build, deliver, install, first import, the supervised
  workflow, upgrade, uninstall;
- an end-to-end test against a local isc-dhcpd container, never ns10.

Not in this leg: `mooring-helper`, `POST /v1/deployments`, writing to the
config folder, restarting dhcpd, legs 7 and 9–11.

## 2. Decisions

| Decision | Who |
| --- | --- |
| Config folder mounted read-only; the API never writes it in this leg | Dan |
| Delivery: build on the laptop, `docker save \| ssh ns10 docker load`, compose references the version tag, the install guide records the image ID; no registry | Dan |
| Leg name 8a (it is leg 8's image and compose work); the leg table's 8 becomes 8b | Claude's call |
| Base image `gcr.io/distroless/static-debian12`, pinned by digest; builder `golang:1.27` pinned by digest; `CGO_ENABLED=0`, `-trimpath` | Claude's call (§9.3 "distroless or scratch") |
| Version = `git describe --tags --always --dirty`, set with `-ldflags -X`; image tag `mooring-api:<version>`; a `-dirty` build is refused by the build script | Claude's call |
| Image ID: `docker save`/`load` keep the image ID (not a repo digest, there is no registry), so the guide records `docker image inspect -f '{{.Id}}'` on the laptop and checks it on ns10 | Claude's call |
| `.dockerignore` excludes everything except `go.mod`, `go.sum`, `cmd/`, `internal/`; `template/` can never enter the build context | Claude's call (binding rule: no secrets) |
| `mooring-api healthcheck` subcommand for Docker's `HEALTHCHECK` (distroless has no shell or curl) | Claude's call |
| A second compose project (`deploy/compose.yml`, project `mooring`), not an edit of ns10's existing isc-dhcp compose; all host paths and addresses from `.env` (target-agnostic) | Claude's call (§9.3 leaves it open) |
| Hardening: `read_only: true`, `cap_drop: [ALL]`, `no-new-privileges`, `user: "1000:1000"`, restart `unless-stopped`, json-file log rotation | Claude's call (anti-goal: the API container can do no more than it needs) |
| Port published on an address from `.env` (`MOORING_BIND`), required; TLS hosts required (`MOORING_TLS_HOSTS`); compose refuses to start without them | Claude's call |
| Data volume is a host bind directory (`MOORING_DATA_DIR`, owned 1000:1000, mode 700) under the project directory, so it is backed up with the rest of `/dockerdata` | Claude's call |
| Host layout: `/dockerdata/<project>/compose.yml` with the data folder beneath it; on ns10 `/dockerdata/mooring/compose.yml` and `/dockerdata/mooring/data` (Dan is moving away from `/dockerdata/data/…`; isc-dhcp's config stays at `/dockerdata/data/isc-dhcp/config` until he moves it) | Dan |
| Host port above 8443: `MOORING_PORT`, example 18443, published on `MOORING_BIND`; the container listens on 8443 | Dan (above 8443); Claude's call (18443) |
| Adopt is built | Dan |
| The installable file is produced in the container: `mooring-api render` (run with `docker compose exec`) writes the rendered draft head, real secret included, to `/data/staged/dhcpd.conf` (mode 600, dir 700) and prints the path and SHA-256, never content. The API never returns the secret, and `GET /v1/export` stays masked model JSON | Dan (2026-11-29) |
| `serve` refuses to start when the data dir is not writable (a Docker-created root-owned dir otherwise fails later); warns when it is wider than 700 | Claude's call (silent-failure rule) |
| The live file path is configuration (`-config` / `MOORING_CONFIG`); unset, the live endpoints answer 404 `no_live_file`; set but unreadable, 503 `live_unreadable`; `serve` starts either way and logs a warning | Claude's call |

## 3. New endpoints

- `POST /v1/import/live` (no body): the first import, read from the live
  file. Same rules as `POST /v1/import` (empty store, round trip holds,
  `[REDACTED]` refused).
- `GET /v1/live`: the live file's SHA-256 and size, and two comparisons, each
  `{equal: bool, semantic_diff: [...]}` with secrets masked: live against the
  draft's **base** revision (has anyone changed ns10 since Mooring last
  recorded it?) and live against the draft **head** (has the draft been
  installed?). Plus `rendered_equal`: whether the live bytes equal the
  rendered head byte for byte.
- `POST /v1/live/adopt` (`If-Match`: the draft head), Dan: build it:
  - live bytes equal the rendered head → the head becomes the new base,
    the draft is emptied, an audit row records the live SHA-256; 200;
  - live equals the base already (nothing installed) → 200 `changed: false`;
  - semantically equal to the head but different bytes (reformatted by
    hand) → 409 `live_reformatted`; a later drift check compares bytes, so
    Mooring records only what it rendered;
  - anything else → 409 `live_drift` with the masked semantic diff.

## 4. Dan's answers (2026-11-29)

0. **Render path:** `mooring-api render` to the data volume (§2); the operator
copies the staged file into the config folder after `dhcpd -t`.


1. **Adopt:** build it (Task 3).
2. **Where on ns10:** `/dockerdata/mooring/compose.yml`, data in
   `/dockerdata/mooring/data`; config read from
   `/dockerdata/data/isc-dhcp/config`. The values live only in `.env`.
3. **Port:** a number above 8443: host port 18443 on ns10's LAN address.

## 5. Results

- **Gate:** `gofmt -l .` empty; `go vet ./...`, `go tool staticcheck ./...`,
  `go test ./...` and `CGO_ENABLED=0 go build ./...` clean;
  `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/...` passes
  (11 tests, `TestEndToEnd` about 60 s). The e2e build runs `deploy/build.sh`
  with `MOORING_ALLOW_DIRTY=1`, so a test build of an uncommitted tree is
  tagged `-dirty`.
- **Image (test build):** `mooring-api:12947e8-dirty`, ID
  `sha256:aac9bf14fc276151b1e12950755d1705ccde4a547796971fe713e6ae2a4975b1`,
  39.2 MB on disk (9.94 MB content). The release tag and ID come from
  `deploy/build.sh` on the committed tree.
- **End to end** (`deploy/e2e/e2e_test.go`, `deploy/e2e/compose.e2e.yaml`):
  `compose.yml`'s `mooring-api` beside the pinned isc-dhcpd image
  (`dhcpdtest.Image`) on a bridge network `172.31.250.0/24`, config folder
  read-write for dhcpd and read-only for the API, as on ns10. It walks the
  README with its own commands: `token create` via `docker compose run --rm`
  (one line); `POST /v1/import/live` 201 and `GET /v1/live` base and head
  equal; a reservation added; `docker compose exec mooring-api /mooring-api
  render`; `dhcpd -t` in a throwaway `--network none --read-only --user
  1000:1000` container from `docker inspect -f '{{.Image}}'` of the running
  dhcpd (exit 0, so the README's `--user` stays); backup, the owner-preserving
  `install -o "$(stat -c %u ...)" -g "$(stat -c %g ...)" -m "$(stat -c %a
  ...)"`, `sha256sum -c` against render's hex, atomic `mv`; `docker restart`,
  then after 10 s inspect by name (`true false`, same RestartCount) and
  `Listening on`/`Sending on` lines in the log; ETag via `HEAD
  /v1/draft`, adopt 200 `changed: true`, `GET /v1/live` all equal
  (`rendered_equal` true), draft empty; the API's `/config` mount `RW:
  false`; the live file's bytes and mode unchanged by import and adopt;
  `docker compose logs` free of the token and the fixture's TSIG secret. Fix
  round 1 added the README §7 first install
  before the change: with an empty draft (`changes: []`, `semantic: []`),
  `head.equal` true, render, the secret-free `diff -u` layout review, the
  install, then `rendered_equal` true and adopt 200 `changed: false`. Both
  installs use the README's owner-preserving `install -o "$(stat -c %u)"
  -g "$(stat -c %g)" -m "$(stat -c %a)"` line, and the test checks that
  owner, group and mode are unchanged. Before the second adopt, the README's
  pre-adopt check is asserted: `head.equal` and `rendered_equal` true,
  `base.equal` false.
  dhcpd runs on the bridge network. After the first import of the
  hand-written fixture `rendered_equal` is false (it is not Mooring's
  rendering byte for byte, as `TestLiveRenderedEqual` already shows); it is
  true once the rendered file is installed. Teardown `down -v
  --remove-orphans` always runs, and once before `up -d` so a leftover from an
  interrupted run cannot block the fixed dhcpd container name.
- **Postman CLI 1.73** (`testdata/postman/mooring-8a.json`, local `serve` on
  127.0.0.1 with a temp data dir, `ns10-anon.conf` as the live file and a
  throwaway token, `-k`): 10 requests, 25 assertions, 0 failed. It covers
  `import/live` (201, then 409 on a non-empty store), `live` (base and head
  equal; after a draft change head and `rendered_equal` false), the ETag via
  HEAD, adopt without `If-Match` (428), and adopt with nothing installed
  (200 `changed: false`, the draft kept). The live file was unchanged, the
  server log held neither token nor secret, and the instance was stopped.
- **Review fixes carried into Task 6:** README `IMG=` reads the running
  container's `{{.Image}}`; the sha256 comment names render's second line;
  the upgrade rollback is a command block (`rm -rf data && cp -a ...`); "Run
  the ns10 steps as root (or with sudo)"; the read-only-mount negative test
  writes its scratch compose file into a temp folder and requires `/config`
  to be present.

## 6. Notes for later legs

- **8b, helper:** `mooring-helper` takes over README §8 steps 4–6 (dhcpd
  -t, backup, install, rename, restart, running check) and leg 8a's adopt
  becomes the last step of `POST /v1/deployments`. The e2e harness
  (`compose.e2e.yaml`, `TestEndToEnd`) is the starting point for its tests.
- **8b, config mount:** deployments write the config folder, so the
  `/config` mount becomes `rw` (for the helper, or the API if it writes);
  `mustBeReadOnlyConfig` and the e2e `RW: false` check change with it.
- **8b, drift check:** reuse `GET /v1/live` (base comparison and
  `rendered_equal`, which compares bytes) rather than a second
  implementation.
- **isc-dhcpd's entrypoint** runs `chown -R $PUID:$PGID /config` on every
  start (1000:1000 in the e2e). Check ns10's PUID/PGID and the live file's
  owner and mode before the first install (README §4); the README's install
  line keeps the live file's owner, group and mode.
- The import revision's rendered_sha256 is Mooring's rendering, not the
  hand-written file, so a SHA drift check reports a mismatch until the first
  (layout-only) install; 8b should report that case as "not yet installed",
  not drift.
- The first import on ns10 shows `rendered_equal: false` until the first
  supervised install of a rendered file; README §7 has that install made
  with an empty draft (layout only; adopt answers `changed: false` and
  creates no new revision).
