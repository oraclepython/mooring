# Leg 8a: the API container beside isc-dhcpd

Status: plan approved by Dan 2026-11-29 (with §4 answers); in progress.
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

0. **Render path:** `mooring-api render` to the data volume (§2); the operator copies the staged file into the config folder after `dhcpd -t`.


1. **Adopt:** build it (Task 3).
2. **Where on ns10:** `/dockerdata/mooring/compose.yml`, data in
   `/dockerdata/mooring/data`; config read from
   `/dockerdata/data/isc-dhcp/config`. The values live only in `.env`.
3. **Port:** a number above 8443: host port 18443 on ns10's LAN address.

## 5. Results

(Filled in by Task 6.)

## 6. Notes for later legs

(Filled in by Task 6.)
