# Mooring API: container install guide

Every step that touches ns10 needs Dan's explicit go. Nothing here is run by
the build or the tests. Values such as `/dockerdata/mooring` and port `18443`
are ns10 examples; they live only in `.env` and in this guide. Unless stated,
commands on ns10 run from `/dockerdata/mooring`.
Run the ns10 steps as root (or with sudo).

## 1. What runs and what it can touch

Three containers (compose project `mooring`), all `1000:1000` with a
read-only root filesystem, all capabilities dropped and `no-new-privileges`:

- `mooring-api` mounts the config folder read-write at `/config` (the live
  `dhcpd.conf`; the API installs into it), the data folder at `/data`
  (database, certificate, staged file) and the shared volume `helper-run`
  read-only at `/run/mooring` (it only connects to the helper's sockets: it
  asks on `helper.sock` and, since leg 15b-2, reads the target's events from
  `events.sock`, stores them and opens or closes the dhcpd-ready gate from
  them). It has no Docker socket. It listens on 8443 inside; the
  host port and address come from `.env`.
- `mooring-helper` has no network and mounts `/var/run/docker.sock`,
  `helper-run` (`helper.sock` and `events.sock`), `helper-status` (the
  status-only socket) and `helper-state` (the event spool and cursor). It
  has two roles. On `helper.sock` it accepts four fixed requests (test a
  config file, restart the target, wait for it to be ready, read the newest
  200 of the target's DDNS failure log lines of the last 7 days, masked,
  with their count; this read never queues ahead of a deployment; a read
  that started just before one can delay its first step (the test) by at
  most 10 s) and nothing else. On `events.sock` it publishes the target's
  events (the event publisher, below).
  Access to `docker.sock` is root-equivalent on the host,
  so the helper is the one container to keep minimal. The binary has modes
  (the image runs `run`):
  - `serve`: the request server above;
  - `publish-events`: follows dhcpd's log and Docker's start/die events into
    a spool (volume `helper-state`, `/var/lib/mooring-helper`) and serves it on
    `events.sock` in `helper-run`. It checks its log stream and its event
    stream against each other. After 30 minutes without a log line it reopens
    them from the saved position. A proven hang is published as `stream-hung`;
  - `run`: supervises the two, restarting a child that exits (back-off 1 s
    doubling to 60 s) and logging each exit;
  - `healthcheck`: exit 0 when the status socket accepts and the events socket answers a health
    probe with the follower not stuck, else 1 (the container's Docker healthcheck).
    Stuck means one of these: Docker cannot be inspected; the log stream
    delivers nothing though Docker has lines; or the follower is blocked.
    Docker does not restart an unhealthy container. The remedy is
    `docker compose restart mooring-helper` (needs Dan's go; not during a
    deployment). The position is saved, so missed lines are read again;
  - `events [--after N] [--follow]`: prints the events as JSON lines;
  - `version`. Any other invocation prints the usage and exits 2.
- `mooring-leases` watches `dhcpd.leases` and pushes snapshots to the API.
  It mounts the config folder read-only at `/config`, the helper's
  status-only socket (`helper-status`, read-only: it can only ask whether
  dhcpd runs) and its own socket volume `leases-run` (the API mounts it
  read-only to ask for a read-now). It reaches the API over TLS pinned to
  the API certificate's public key with a `leases`-scoped token. It has no
  Docker socket, no database, no `helper-run` and publishes no port.

On stop the API drains: it waits for a running deployment (up to its stop
grace). Once the helper's listener has closed, the helper finishes the
request it runs but refuses one queued behind it ("helper stopping"), such
as a deployment's wait-ready, which then fails loudly. `mooring-api`
`depends_on` `mooring-helper`, so `docker compose stop` and `down` stop the
API first (its drain finishes a running deployment while the helper still
answers) and `up` starts the helper first. Warning: this order holds only
for those commands. Stopping or recreating the helper alone
(`docker compose stop mooring-helper`, `up -d` after changing only its
image), a Docker daemon restart or a host reboot does not follow it. A
deployment running then ends as `helper_unavailable` or `restore_failed`:
check `GET /v1/deployments` afterwards.

## 2. Build (laptop)

    deploy/build.sh

The last six lines are, in order: the `mooring-api:<version>`,
`mooring-helper:<version>` and `mooring-leases:<version>` tags, then the
mooring-api, mooring-helper and mooring-leases image IDs. Record all six. A dirty tree is refused. The web
stage of the image build runs `npm ci`, so the build host needs npm registry
access (the lockfile and the node image digest pin what it fetches).

## 3. Deliver (needs Dan's go)

    docker --context default save mooring-api:<version> mooring-helper:<version> mooring-leases:<version> | ssh <host> docker load
    docker image inspect -f '{{.Id}}' mooring-api:<version> mooring-helper:<version> mooring-leases:<version>   # on the host

All three IDs on the host must equal build.sh's last three lines (api, helper, leases). There is no
registry.

`build.sh` builds in the `default` Docker context; `--context default` makes
`docker save` read the same image store even when another context (such as
Docker Desktop's `desktop-linux`) is current. Without it, `docker save` fails
with `No such image`.

## 4. Install (needs Dan's go)

On ns10:

1. Create the data folder (this also creates `/dockerdata/mooring`):
   `install -d -o 1000 -g 1000 -m 700 /dockerdata/mooring/data`.
   If Docker creates it instead, it is root-owned and `serve` refuses to start.
2. Copy `deploy/compose.yml` to `/dockerdata/mooring/compose.yml`.
3. Write `/dockerdata/mooring/.env` from `deploy/.env.example`: version tag,
   `MOORING_CONFIG_DIR=/dockerdata/data/isc-dhcp/config`,
   `MOORING_DATA_DIR=/dockerdata/mooring/data`, `MOORING_BIND` (ns10's LAN
   address), `MOORING_PORT=18443`, `MOORING_TLS_HOSTS` (the same address plus
   any name clients use), `MOORING_DOCKER_GID` (the docker group's GID:
   `getent group docker | cut -d: -f3`) and `MOORING_TARGET` (the dhcpd
   container name, `isc-dhcpd`). `MOORING_TARGET_STOP_S` is optional (restart
   stop timeout in seconds, 1 to 49: it must stay below the helper timeout
   60 minus 10 s for the start, or mooring-helper refuses to start; empty
   means Docker's default of 10 s). `MOORING_HELPER_QUIET_CHECK` (`on` by
   default, or `off`) and `MOORING_HELPER_QUIET_CHECK_S` (quiet period in
   seconds, default 1800, accepted 300 to 86400) are optional too:
   mooring-helper refuses to start with anything else. With
   the quiet check `off`, a log that hangs while dhcpd runs is noticed only
   when dhcpd stops, and an event stream that hangs while dhcpd is stopped
   hides the next start: then restart the helper. Compose
   refuses to start if a required one is unset. `.env`
   holds host addresses; never commit it. Also set `MOORING_API_PIN`: compose
   refuses an empty value, so write any placeholder (such as `pending`) now
   and replace it in step 8. `MOORING_LEASE_HISTORY_DAYS` is optional (days
   of lease history kept, default 90, 0 keeps everything).
   `MOORING_HISTORY_DAYS` is optional (days of change history kept, default
   180, accepted 30 to 3650). Also optional are
   `MOORING_DRIFT_SAFETY_POLL` (`on` by default, `off` disables the poll) and
   `MOORING_DRIFT_SAFETY_POLL_S` (seconds between safety re-checks of
   `dhcpd.conf`, default 60, accepted 60 to 120). A drift check that fails (at start-up or after a change) is retried at the next safety-poll tick; with `MOORING_DRIFT_SAFETY_POLL=off` it is retried only at the next change of the file or the end of the next deployment.
   DNS reconciliation (leg 15d) has three optional variables:
   `MOORING_DNS_WRITES` (`on` lets Mooring write DNS records; default `off`),
   `MOORING_DNS_SWEEP_HOURS` (hours between safety-net sweeps, 1 to 168,
   default 24) and `MOORING_DNS_PORT` (the zone primaries' port, default 53;
   for tests only).
4. Confirm the container name with `docker ps` (this guide says
   `isc-dhcpd`), then check that it mounts the config FOLDER, not the file:

       docker inspect -f '{{json .Mounts}}' isc-dhcpd

   The `/config` source must be the folder `/dockerdata/data/isc-dhcp/config`.
   If isc-dhcpd mounts the single file instead, stop and ask: an atomic
   rename (§9) would not reach it.
5. Check who owns the live file. isc-dhcpd re-owns `/config` to its
   `PUID:PGID` at every start (`chown -R` in its entrypoint):

       docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' isc-dhcpd | grep -E '^P[UG]ID='
       stat -c '%u:%g %a' /dockerdata/data/isc-dhcp/config/dhcpd.conf

   mooring-api reads and writes the folder as UID 1000. Precondition: the
   live `dhcpd.conf` must be owned by UID 1000 and the folder writable by
   UID 1000. Every deployment writes its backup and temp file with the live
   file's owner, and mooring-api runs with `cap_drop: [ALL]`, so it can give
   a file no other owner: with another owner every deployment fails at step
   `backup`. If PUID is not 1000, stop and ask. The expected case is
   `PUID:PGID` = `1000:1000`, which matches mooring-api. A different group
   is fine: if PGID differs, add that GID to
   mooring-api with `group_add: ["<PGID>"]` under `services: mooring-api:` in
   `/dockerdata/mooring/compose.override.yml` (Compose loads it automatically
   beside `compose.yml`, so every later command picks it up) and keep the
   file 0640. Do not widen the mode. The file holds the TSIG secret and is never made
   other-readable. Backups (`cp -p`) keep the live file's mode, so it must
   already be tight. Otherwise mooring-api answers 503 `live_unreadable`
   after an isc-dhcpd restart.
6. `docker compose up -d mooring-helper mooring-api`, then
   `docker compose ps` until the API is `healthy`. (Leave `mooring-leases`
   for step 8: it refuses a placeholder pin and has no token yet.)
7. Read the certificate fingerprint (SHA-256 of the certificate DER, hex):

       docker compose logs mooring-api | grep '"msg":"listening"'

   The `fingerprint` field is the value. Verify it from the laptop:

       openssl s_client -connect <addr>:18443 </dev/null 2>/dev/null \
         | openssl x509 -outform DER | sha256sum

   The two must match.
8. Set the leases pin and start the service (needs Dan's go). Compute the
   API certificate's public-key pin as in §6, put it in `.env` as
   `MOORING_API_PIN=<value>` (bare base64 or `sha256//<value>`), create the
   leases token (§5) and then `docker compose up -d mooring-leases`.

## 5. Token (needs Dan's go)

    docker compose exec mooring-api /mooring-api token create

The token is printed once on stdout; store it outside git. (With the service
stopped, `docker compose run --rm mooring-api token create` does the same.)

Keep the token out of argv and shell history: read it once, write a 0600
header file, and have curl read the header from it (`-H @file`, curl 7.55
or later):

    read -rs TOKEN
    ( umask 077; printf 'Authorization: Bearer %s\n' "$TOKEN" > ~/.mooring-auth )
    unset TOKEN

A second token, scoped `leases`, is for `mooring-leases` (needs Dan's go):

    docker compose exec mooring-api /mooring-api token create -scope leases

Write it into `/dockerdata/mooring/.env.leases` without echoing it or
leaving it in history, then start the service:

    read -rs TOKEN
    ( umask 077; printf 'MOORING_LEASES_TOKEN=%s\n' "$TOKEN" > /dockerdata/mooring/.env.leases )
    unset TOKEN
    docker compose up -d mooring-leases

Without the file `mooring-leases` logs once that the leases mirror is off
and idles. Rotate the token the same way.

## 6. Calling the API

Base URL `https://<MOORING_BIND>:<MOORING_PORT>`; every call sends
`-H @$HOME/.mooring-auth` (above). The certificate is self-signed: after the
fingerprint was checked once (step 4.7), `curl -k` is acceptable, but
stronger is `--pinnedpubkey sha256//<base64>` or saving the certificate once
and passing it with `--cacert`. The pin is a hash of the public key, not the
fingerprint above; compute it once from the laptop:

    openssl s_client -connect <addr>:18443 </dev/null 2>/dev/null \
      | openssl x509 -pubkey -noout | openssl pkey -pubin -outform DER \
      | openssl dgst -sha256 -binary | base64

## 7. First import (needs Dan's go)

    curl -k -X POST -H @$HOME/.mooring-auth \
      https://<addr>:18443/api/v1/import/live

Imports the live file (`/config/dhcpd.conf`). The live file is read under the
request body limit (`MaxBody`, default 4 MiB = 4194304 bytes); a larger file
is refused, so compare it with your file's size first. If the config folder
is missing or unreadable the live endpoints answer 404 `no_live_file` or 503
`live_unreadable`.

**The first install changes the file's layout.** After the first import,
`GET /v1/live` shows `base.equal` and `head.equal` true but
`rendered_equal: false`: the file is hand-written, not in Mooring's layout,
so the first rendered file differs in bytes though not in meaning. Make the
first install (§9) with an **empty** draft, so layout is the only
difference:

- `GET /v1/draft` shows `"changes": []` and `GET /v1/draft/diff` an empty
  `semantic` list; `render` works on an empty draft (it renders the head,
  which is then the base).
- Before copying, `GET /v1/live` must show `head.equal: true` (true here only
  because the draft is empty, so the head is the imported file).
- Review the layout change on ns10 without printing the key's secret line:

      diff -u dhcpd.conf /dockerdata/mooring/data/staged/dhcpd.conf | grep -v -i secret | less

  (run in `/dockerdata/data/isc-dhcp/config`). The `grep -v` assumes each
  `secret` statement is on one line.

After that install `rendered_equal` is true, and it stays true after every
later deployment (a reconcile of a hand edit, §8b, can make it false until
the next deployment). Adopting it answers 200 `changed: false`: the head
already is the base, so there is nothing new to record.

## 8. Deploying a change (normal path; each deployment needs Dan's go)

The API validates, backs up, installs and restarts dhcpd through the helper
in one call. Every step below that changes ns10 needs Dan's go; the reads and
the validation do not touch dhcpd.

Before the first deployment the first import (§7) must be done and
`GET /v1/drift` must show `"drift": false`. Drift is semantic (§8b), so the
hand-written live file just imported is not drift: the first deployment
then also changes the file's layout. To review that layout change on its
own first, make §7's empty-draft first install before it (recommended).

1. Edit the draft through the API.
2. Review it: `GET /v1/draft/diff`.

       curl -k -s -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/draft/diff

3. Validate (render plus `dhcpd -t` through the helper; nothing is installed):

       curl -k -s -X POST -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/draft/validate

   It must answer 200 with `"ok": true`. If dhcpd rejects the file it still
   answers 200, with `"ok": false` and `problems` listing dhcpd's lines
   (secrets masked): fix the draft and validate again. A 503
   `helper_unavailable` means the helper cannot be reached (see below); a
   502 `deploy_failed` (`step: test`) means the helper failed to run the
   test; a 409 `deployment_running` means a deployment or restore runs (the
   helper takes one request at a time): wait and retry. Validate needs no
   ETag.
4. Get the draft head's ETag:

       curl -k -sI -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/draft | grep -i '^etag'

5. Deploy (needs Dan's go; this restarts isc-dhcpd, about 10 s without DHCP
   unless `MOORING_TARGET_STOP_S` is set, see §10a):

       curl -k -s -X POST -H @$HOME/.mooring-auth -H 'If-Match: <etag>' \
         https://<addr>:18443/api/v1/deployments

   (`-I` sends HEAD; if the server does not answer it, use
   `curl -k -s -D - -o /dev/null`.)

The answers:

- **201**: applied. The body is the deployment (`id`, `revision_id`,
  `status: applied`, `rendered_sha256`, `backup`, `problems`, `started`,
  `finished`); the `ETag` header is the new revision. The file is installed,
  dhcpd restarted on it and became ready, and the draft head is now the base
  (the draft is empty).

Refusals and failures are `application/problem+json`; besides the code they
carry `step` (where it stopped), `deployment_status`, `problems` (dhcpd's
masked lines) and `deployment` (the row, once there is one).

- **428 / 412**: the `If-Match` header is missing, or is not the draft
  head's current ETag (re-read it, step 4).
- **409 `drift`**: the live file does not mean the same as the base, the
  last deployed revision (someone edited it by hand; §8b). Nothing was
  changed; deployments and restores stop until it is resolved, reads keep
  working. The answer carries the
  masked `semantic_diff` (none when the live file does not parse);
  `GET /v1/drift` shows the same. A 409 `drift` with `step: read` means the
  live file changed between the check and the backup; nothing was changed
  either. Decide with Dan how to resolve it before retrying: reconcile
  (§8b) to keep the hand edit, or undo the edit by hand.
- **409 `deployment_running`**: another deployment is in progress. Every
  write route answers it meanwhile. Wait for it (`GET /v1/deployments`) and
  retry.
- **409 `empty_draft`**: the draft has no changes; there is nothing to
  deploy. (409 `not_imported`: run the first import, §7.)
- **503 `live_unreadable`**: the live file cannot be read (as in §7).
- **422 `dhcpd_test_failed`**: `dhcpd -t` rejected the rendered file. Nothing
  was changed. The masked problem lines are in the answer; fix the draft.
- **502 `deploy_failed`, status `restored`**: the install or the restart
  failed after the live file was replaced. The old file is back, dhcpd was
  restarted on it, and the draft is kept. Read `step` and `problems` (also
  `GET /v1/deployments/<id>`), fix the cause, and try again. A 502
  `deploy_failed` with status `failed` means a helper step failed before
  anything was changed; a 500 `deploy_failed` is an internal step failure,
  also with nothing changed.
- **500 `restore_failed`**: STOP. The old file could not be put back, or
  dhcpd did not come up on it. dhcpd may be down. Tell Dan. Check the state:

      curl -k -s -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/live
      docker inspect -f '{{.State.Running}} {{.State.Restarting}} {{.RestartCount}}' isc-dhcpd

  Manual recovery on ns10 (needs Dan's go): take the newest backup and
  install it as in §9 step 5 and restart:

      cd /dockerdata/data/isc-dhcp/config
      B="$(ls -t dhcpd.conf.mooring-* | head -1)"
      install -o "$(stat -c %u dhcpd.conf)" -g "$(stat -c %g dhcpd.conf)" -m "$(stat -c %a dhcpd.conf)" "$B" dhcpd.conf.new
      mv dhcpd.conf.new dhcpd.conf
      docker restart isc-dhcpd

  Check the restart as in §9 step 6, then look at `GET /v1/drift`.
- **500 `deploy_unrecorded`** (`step: adopt`, `rollback` or `record`): the
  install and the restart succeeded and dhcpd serves the new file, but
  Mooring could not store that. It tries again at once; what it still cannot
  store becomes a question on **Operations > Activity** (see "A deployment
  waits for your answer" below). Check the store (disk space, permissions),
  then answer **Finish the deployment**. Do not adopt or reconcile: both are
  refused while the question is open. Tell Dan.
- **500 `draft_unreadable`** (after a restore): the restore was applied and
  recorded, but the draft could not be read back for the new ETag. Do not
  restore again; `GET /v1/draft` gives the ETag.
- **503 `helper_unavailable`**: the API cannot reach mooring-helper (or no
  helper socket is configured). Nothing was changed. Check `docker compose ps` and `docker compose logs
  mooring-helper`; use §9 only if the helper cannot be fixed.
- **After a dockerd restart** (a Docker upgrade, a host reboot), restart the
  helper from `/dockerdata/mooring`: `docker compose restart mooring-helper`.
  Its bind-mounted `docker.sock` can point at a stale socket inode; every
  deployment and validate then fails loudly at step `test` until it is
  restarted.
- **A deployment waits for your answer** (a red band in the web page, the
  notification `deployment-attention`, 409 `deployment_unresolved` on every
  change): Mooring stopped in the middle of a deployment or restore, looked
  at its next start, and dhcpd does not run on the live file, or the file is
  neither the old nor the new one. Mooring never restarts dhcpd and never
  replaces the file by itself. `GET /v1/operations/<deployment id>` says why
  and which answers fit; Dan gives one, on the operation's page or with
  `POST /v1/operations/<id>/resolve`:
  - `finish`: dhcpd is restarted on the live file, unless it already runs on
    it, and the result is recorded;
  - `put_back`: the backup from before this deployment replaces the live
    file and dhcpd restarts; the draft is kept;
  - `acknowledge`: Dan has dealt with it by hand; the deployment stays
    `interrupted` and drift (§8b) shows the rest.

  The question closes by itself when dhcpd loads the live file, however it
  was started. If dhcpd already ran on the new file at the start, there is no
  question: the deployment is `applied`, "finished after a restart of
  Mooring". DNS jobs wait while a question is open. Look first:

      docker inspect -f '{{.State.Running}}' isc-dhcpd
      docker logs --tail 50 isc-dhcpd

  If dhcpd is stopped, check the live file before `finish`, with `dhcpd -t`
  as in §9 step 4, leaving out the staged-file `-v` line (the folder mount
  already holds the live `dhcpd.conf`):

      IMG="$(docker inspect -f '{{.Image}}' isc-dhcpd)"
      docker run --rm --network none --read-only --user 1000:1000 \
        -v /dockerdata/data/isc-dhcp/config:/config:ro \
        --entrypoint dhcpd "$IMG" -t -4 -cf /config/dhcpd.conf \
        && echo "dhcpd -t OK" || echo "dhcpd -t FAILED: put the old file back"

After a deployment:

    curl -k -s -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/deployments
    curl -k -s -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/drift

`GET /v1/deployments` answers `{"deployments": [...]}`, newest first (one
deployment: `GET /v1/deployments/<id>`). `GET /v1/drift` answers `drift`,
`rendered_equal`, `semantic_diff`, `live_sha256`, `deployed_sha256` (and
`parse_error` if the live file does not parse). After a deployment the
newest one must be `applied`, and `drift` must be `false` with
`rendered_equal: true` and the two SHA-256 values equal.

DDNS failures happen at lease time, not at deploy time. To see them:

    curl -k -s -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/ddns
    curl -k -s -H @$HOME/.mooring-auth "https://<addr>:18443/api/v1/deployments/<id>?ddns=1"

`GET /v1/ddns` (optional `?since=<RFC 3339>`, within 7 days; default the
last applied deployment's start) answers the newest 200 of dhcpd's DDNS
failure lines, masked, with `total` (all matches) and `truncated`.
`?ddns=1` adds `ddns_failures` (that total) for the latest applied
deployment only; any other deployment gets `ddns_failures_unavailable`.
Neither waits for the helper: a 409 `helper_busy` means it was running
another request; try again.

### Backups

Each deployment keeps the replaced file as
`dhcpd.conf.mooring-<UTC stamp>-<last 8 hex digits of the deployment id>`
next to the live file, with the live
file's owner, group and mode, plus a copy in `/data/backups` (0600). They are
never pruned. They hold the TSIG secret: do not copy them out of the host
and delete old ones by hand only with Dan's go.

## 8a. Restoring an earlier deployment (needs Dan's go)

    curl -k -s -X POST -H @$HOME/.mooring-auth -H 'If-Match: <etag>' \
      https://<addr>:18443/api/v1/deployments/<id>/restore

`<id>` is an `applied` deployment from `GET /v1/deployments`, or the import
revision's id (`GET /v1/revisions`, cause `import`) to go back to the file as
first imported. The ETag is the draft head's (§8 step 4). It installs that
revision's rendering through the same pipeline as §8 (validate by
`dhcpd -t`, backup, install, restart, wait), so it restarts isc-dhcpd and
gives the same answers, plus:

- **409 `draft_not_empty`**: the draft has pending changes; deploy or reset
  them first (`DELETE /v1/draft`), so no work is lost.
- **409 `not_restorable`**: that deployment never installed its revision
  (status `failed`, `restored`, `restore_failed` or `interrupted`).
- **409 `already_current`**: that revision is already the deployed one, or
  renders to the same bytes as it; nothing was installed or recorded (and
  dhcpd was not restarted).
- **404 `not_found`**: no such deployment or import revision.
- **409 `drift`**: the live file does not mean the same as the base (§8b);
  a restore never overwrites a hand edit.

On 201 the body is the new deployment (its `revision_id` is the restored
revision) and the `ETag` header is the draft's new head: a new revision with
cause `rollback`, a copy of the restored one, is now the base. History is
never rewritten. `GET /v1/drift` must then show `"drift": false`.

### Preserved copies

A preserved copy is a complete copy of the deployed state that no clean-up
removes; only you delete it. Make one in **Operations > Deployments >
Preserved** (**Preserve current deployment**, with a note) before a risky
change. The draft's pending changes are not in it. The same page restores and
deletes copies.

Each copy is a folder, `/dockerdata/mooring/data/preserved/<id>/`, mode 0700:

- `dhcpd.conf` (the live file, with the TSIG keys), `dhcpd.leases` (unless
  there was none), `model.json`, `mooring.db` (the database at that moment)
  and `deployment.json` (when a deployment installed this state);
- `RESTORE.txt` (the steps below), `SHA256SUMS` (for `sha256sum -c`) and
  `manifest.json` (every file with its size and SHA-256).

It holds secrets: do not copy it off the host without Dan's go. **It does not
survive losing the disk**: it is on the same disk as what it copies.

**Restore** on that page installs the copy's revision through the pipeline
above, so it restarts isc-dhcpd. It uses Mooring's own data, so a copy marked
damaged still restores; do not use its damaged file by hand.

| Item | Restore button | By hand |
| --- | --- | --- |
| dhcpd.conf, with its TSIG keys | yes | |
| Mooring's configuration data | yes | |
| Backup of the file being replaced | yes | |
| dhcpd test and restart | yes | |
| dhcpd.leases | no | only if the current file is lost or damaged; stop dhcpd first (A) |
| Mooring's database (history, settings, tokens) | no | only if the database is lost; stop Mooring first (B) |
| .env, .env.leases, TLS key | no | not in the copy; use your own backup |

The steps by hand, on ns10, each needing Dan's go. Each block stops at the
first command that fails. Set the copy first:
`C=/dockerdata/mooring/data/preserved/<id>`.

**A. Leases**, only if the current `dhcpd.leases` is lost or damaged. An old
file makes dhcpd forget newer leases, and it can then hand out addresses that
are in use.

    ( set -eu
      cd "$C"
      sha256sum -c SHA256SUMS
      test -f dhcpd.leases
      cd /dockerdata/data/isc-dhcp/config
      R=dhcpd.leases; [ -f "$R" ] || R=dhcpd.conf   # whose owner and mode to copy
      docker stop isc-dhcpd
      [ ! -f dhcpd.leases ] || cp -p dhcpd.leases "dhcpd.leases.bak-$(date +%Y%m%dT%H%M%S)"
      install -o "$(stat -c %u "$R")" -g "$(stat -c %g "$R")" -m "$(stat -c %a "$R")" "$C/dhcpd.leases" dhcpd.leases
      T="$(date -u +%FT%TZ)"
      docker start isc-dhcpd
      sleep 10
      docker logs --since "$T" isc-dhcpd 2>&1 )

If it stopped after `docker stop`, dhcpd is down: `docker start isc-dhcpd`.

**B. Database**, only if Mooring's database is lost or damaged.

    ( set -eu
      cd "$C"
      sha256sum -c SHA256SUMS
      cd /dockerdata/mooring
      docker compose stop
      D="data/db.old-$(date +%Y%m%dT%H%M%S)"; mkdir -m 700 "$D"
      for f in data/mooring.db data/mooring.db-wal data/mooring.db-shm; do [ ! -e "$f" ] || mv "$f" "$D"/; done
      install -o "$(stat -c %u data)" -g "$(stat -c %g data)" -m 600 "$C/mooring.db" data/mooring.db
      docker compose up -d )

Then log in and look at **Operations > Drift**: it compares the live
`dhcpd.conf` with the restored data. Copies made after this one are listed again:
Mooring finds them on disk at its start. Restore needs the copy's revision in
the database; when it is not there, use C.

**C. No Mooring at all.**

    ( set -eu
      cd "$C"
      sha256sum -c SHA256SUMS
      IMG="$(docker inspect -f '{{.Image}}' isc-dhcpd)"
      docker run --rm --network none --read-only --user 1000:1000 \
        -v /dockerdata/data/isc-dhcp/config:/config:ro \
        -v "$C/dhcpd.conf:/config/dhcpd.conf:ro" \
        --entrypoint dhcpd "$IMG" -t -4 -cf /config/dhcpd.conf
      cd /dockerdata/data/isc-dhcp/config
      cp -p dhcpd.conf "dhcpd.conf.bak-$(date +%Y%m%dT%H%M%S)"
      install -o "$(stat -c %u dhcpd.conf)" -g "$(stat -c %g dhcpd.conf)" -m "$(stat -c %a dhcpd.conf)" "$C/dhcpd.conf" dhcpd.conf.new
      mv dhcpd.conf.new dhcpd.conf )

Then restart and check as in §9 step 6.

### What a deployment changed

Open a deployment in the list. **Changes** shows, like a git diff, what it
changed, or what restoring it would change in the live `dhcpd.conf` as it is
now, hand edits included. **File** shows its whole file. Key secrets are masked;
when only a secret differs, the page says so. **Restore** is at the top of the
page. The path leads back to the same page of the list.

### Deployment retention

Old deployments are removed. The rules are in **Settings > Mooring >
Retention**; 0 switches the normal rule or the hard limit off. The defaults
are 30 days, keep 10 and 6 months.

- **Normal rule** (`deployment_days`, `deployment_keep`): a deployment older
  than the days goes, unless it is the current one or one of the `keep` applied
  ones before it.
- **Hard limit** (`deployment_max_months`): a deployment older than the months
  goes. The clean-ups Mooring runs by itself still keep the current one and the
  `keep` before it, so a wrong clock cannot remove them all; **Clean up now**
  removes them too, the current one included.

The clean-up runs at Mooring's start, every `audit_prune_hours`, after a
deployment or restore, and on
**Operations > Deployments > Clean up now**. It never runs during a deployment,
restore or restart, and removes nothing while the clock is behind a recorded
deployment. That skip is notified once a day.

It removes the deployment's record and both its backup files (in the config
folder and in `data/backups/`). The change history, the revisions and the
preserved copies stay. The backups of an interrupted deployment, whose record
does not name them, go with it too. A deployment that is running or waits for
an answer is never removed. A deployment it cannot remove stays, is logged
(`deployment not removed by retention`), is notified once a day and is tried
again at the next run.

`GET /v1/deployments/retention` says how many deployments **Clean up now** would
remove; with `?automatic=true`, how many Mooring would by itself. Saving the rules removes nothing; when some
deployments are due under them, it asks first, with that count.

## 8b. Drift and reconcile (each reconcile needs Dan's go)

**What drift means.** The live file is drift when it does not mean the same
as the base (the last deployed, restored, adopted or reconciled revision):
any added, removed or changed statement, value, host, key, zone or comment
is drift, and so is a changed key secret (the diff shows it masked). A file
that does not parse is drift too. Not drift, because nothing a person wrote
is lost when Mooring writes the file again:

- the order of hosts, subnets, shared networks, zones and subclasses among
  themselves (dhcpd does not use it); moving one across a statement whose
  position matters, or reordering anything else, is drift;
- where a free-standing comment sits among those blocks (its text still
  counts);
- the spelling of a value that means the same to dhcpd (`true` and `on`, a
  MAC address in upper or lower case), indentation and blank lines.

`GET /v1/drift` shows `drift` (this rule) and `rendered_equal` (the bytes
equal Mooring's rendering of the base). `drift: false` with
`rendered_equal: false` is a layout-only difference: deployments go ahead,
and the next one writes the file in Mooring's layout again, with the same
content. Deployments and restores refuse a drifted file (409 `drift`,
§8, §8a).

**Has dhcpd loaded the file?** `GET /v1/drift` also carries `dhcpd.state`:
`stale` when the live file changed after dhcpd last started (its inode change
time is later than dhcpd's start), for example after a hand edit and
reconcile, which adopt the file without a restart; `loaded` when it did not;
`not_running` or `unknown` otherwise. When it is `stale`, `docker restart
isc-dhcpd` loads the file (Dan's step). An edit within 10 s after dhcpd
starts is not flagged (the image's start-up chown changes the file's ctime).

**Reconcile: keep a hand edit.** When someone edited the live file on ns10
and Dan wants to keep the edit, record it in Mooring as the new base. It
installs nothing and does not restart dhcpd.

1. Look at the edit: `GET /v1/drift` (the masked `semantic_diff`). Agree
   with Dan that it stays.
2. The draft must be empty: `GET /v1/draft` shows `"changes": []`. Pending
   work is deployed first, or dropped with `DELETE /v1/draft` (needs the
   ETag), since draft changes cannot be replayed onto a changed base.
3. Get the draft head's ETag (§8 step 4).
4. Reconcile (needs Dan's go):

       curl -k -s -X POST -H @$HOME/.mooring-auth -H 'If-Match: <etag>' \
         https://<addr>:18443/api/v1/reconcile

The answers:

- **201**, `"changed": true`: a revision with cause `reconcile` (its parent
  the old base) is now the base; the body is the draft view with
  `revision` and the masked `semantic_diff` that was recorded, and the
  `ETag` header is the new head. `GET /v1/drift` now shows
  `"drift": false` (and `rendered_equal: false` while the file keeps its
  hand layout, until the next deployment).
- **200**, `"changed": false`: there was no drift; nothing was recorded.
- **409 `draft_not_empty`**: deploy or reset the draft first (step 2).
- **409 `deployment_running`**: wait and retry. **409 `not_imported`**: §7.
- **422 `live_unparseable`**, or an import refusal (`masked_secret`,
  `invalid_model`, new L3 error findings relative to the base, `reimport`,
  `self_check` for a failed round trip): the live file cannot become the
  base as it is. Fix it on ns10 with Dan's go, or put a backup back, then
  reconcile again.
- **404 `no_live_file`**, **503 `live_unreadable`**: as in §7.
- **428 / 412**: the `If-Match` header is missing or stale.

Reconcile also resolves a `deploy_unrecorded` at step `rollback` (§8): the
live file is the restored revision, and the reconcile records it.

**Audit.** Every authenticated request leaves one audit row (with the live
file's SHA-256 where it was read). Unauthenticated requests (401) are not
stored one by one: they are counted into one row per minute (count and
number of distinct remote addresses) and logged at most once a minute.
Audit rows and drift events older than `MOORING_AUDIT_RETENTION_DAYS`
(optional, in `.env`; default 365, `0` keeps everything) are deleted at the
API's start and then every `audit_prune_hours` hours (a Mooring setting,
default 24); the newest drift event always stays. Expired login sessions are
deleted at the same times, whatever the retention is. Revisions, deployments
and backups are never pruned.
`MOORING_PROFILE` (optional, in `.env`; `ns10` enables the ns10 checks) is
passed to the API by `compose.yml`.

## 8c. DNS probe (needs Dan's go)

Read-only. For every `zone` block of the applied config the probe does an
AXFR (zone transfer) from the zone's `primary`, signed with the zone's TSIG
key, to learn whether Technitium allows it. It changes nothing and prints
outcomes only, never a record or a secret. It talks to port 53 of each
primary; `MOORING_DNS_PORT` overrides the port.

```
docker compose exec mooring-api /mooring-api dns-probe
```

One line per zone, sorted by name:

```
zone 0.10.in-addr.arpa. server 192.0.2.1: <reason it failed>
zone wired.example. server 192.0.2.1: ok, 12 A, 0 PTR
no zone blocks in the applied config
```

Exit code 0 when every zone transferred (or there are no zones), 1 with
`dns-probe: <k> of <n> zones failed` otherwise.

If a zone says REFUSED: allow zone transfer for that key in Technitium for
that zone; the build does not wait for it.

### Technitium settings for Mooring

Per zone, in Technitium (found on ns10, 2026-12-11):

- **Key:** the zone's `key` in `dhcpd.conf` (`mooring-key` on ns10) exists in
  Technitium with the same name and secret.
- **Dynamic Updates:** allowed from the API container's address. Mooring
  sends from its Docker bridge network (on ns10 `172.20.0.2`), not from the
  host's address: allow `172.20.0.0/16`.
- **Security policy:** `mooring-key` for the zone name **and** for
  `*.<zone>` (e.g. `*.wired.homelab.org`, `*.30.168.192.in-addr.arpa`).
  Technitium matches the policy name exactly, so the zone name alone refuses
  every host record.
- **Zone transfer:** allowed for the same address with `mooring-key`;
  otherwise Mooring works per name and cannot see records it didn't write.

Reading the answers: a wrong secret or unknown key gives **NOTAUTH** (Mooring
reports a TSIG error); a signed update refused by the zone's address list or
policy gives **REFUSED** (`update_refused`). Technitium's log names the
reason ("request IP address is not allowed", "due to Dynamic Updates
Security Policy").

## 9. Manual install, when the helper is unavailable (each install on ns10 needs Dan's go)

1. Edit the draft through the API.
2. `GET /v1/draft/diff` and review.
3. Render, from `/dockerdata/mooring`:

       docker compose exec mooring-api /mooring-api render

   It prints two lines on stdout: the staged path, then its SHA-256 (never
   content). Record the SHA-256. Inside the container the path is
   `/data/staged/dhcpd.conf`; on the host it is
   `/dockerdata/mooring/data/staged/dhcpd.conf`.
4. Check the staged file with `dhcpd -t` in a throwaway container from the
   isc-dhcpd image: no network, never touching the running isc-dhcpd or the
   live file. Exit status 0 is required.

       IMG="$(docker inspect -f '{{.Image}}' isc-dhcpd)"   # the running container's exact image; confirm the name with docker ps
       docker run --rm --network none --read-only --user 1000:1000 \
         -v /dockerdata/data/isc-dhcp/config:/config:ro \
         -v /dockerdata/mooring/data/staged/dhcpd.conf:/config/dhcpd.conf:ro \
         --entrypoint dhcpd "$IMG" -t -4 -cf /config/dhcpd.conf \
         && echo "dhcpd -t OK" || { echo "dhcpd -t FAILED: stop here"; false; }

   On failure stop: do not copy, restart or adopt.

5. Copy it over the live file, keeping a backup (backups hold the TSIG
   secret too):

       cd /dockerdata/data/isc-dhcp/config
       cp -p dhcpd.conf "dhcpd.conf.bak-$(date +%Y%m%dT%H%M%S)"
       install -o "$(stat -c %u dhcpd.conf)" -g "$(stat -c %g dhcpd.conf)" -m "$(stat -c %a dhcpd.conf)" /dockerdata/mooring/data/staged/dhcpd.conf dhcpd.conf.new
       # <hex> is render's second line without "sha256:"; the mv runs only if the check prints OK
       echo "<hex>  dhcpd.conf.new" | sha256sum -c - && mv dhcpd.conf.new dhcpd.conf

   On `FAILED` stop: `rm dhcpd.conf.new`; the live file is untouched. The
   `mv` is an atomic rename in the same folder. Both containers mount the
   folder (checked in §4), so they see the renamed file.
6. Restart and check:

       F='{{.State.Running}} {{.State.Restarting}} {{.RestartCount}}'
       docker inspect -f "$F" isc-dhcpd      # note RestartCount
       T="$(date -u +%FT%TZ)"
       docker restart isc-dhcpd
       sleep 10
       docker inspect -f "$F" isc-dhcpd      # want: true false <same count>
       docker logs --since "$T" isc-dhcpd 2>&1 | grep -E 'Listening on|Sending on'

   (dhcpd logs to stderr, hence `2>&1`; `--since "$T"` shows only this
   start's lines.)

   (`docker ps --filter name=` matches substrings; inspect by exact name.)
   The state must be `true false` with the same RestartCount as before, and
   the grep must print lines. If any check fails, roll back and do not
   adopt: `cp -p dhcpd.conf.bak-<stamp> dhcpd.conf && docker restart
   isc-dhcpd`.
7. Adopt. Get the draft head's ETag from the `ETag` response header of
   `GET /v1/draft`, check the live file, then adopt:

       curl -k -sI -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/draft | grep -i '^etag'
       curl -k -s  -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/live   # rendered_equal and head.equal must be true (base.equal is false when the draft had changes)
       curl -k -X POST -H @$HOME/.mooring-auth -H 'If-Match: <etag>' https://<addr>:18443/api/v1/live/adopt

   After a real change the answer must be 200 with `"changed": true`.
   `"changed": false` means nothing new was installed (a forgotten `mv`, a
   rollback): investigate before going on.

   A 409 `live_drift` or `live_reformatted` means the live file is not what
   was rendered; investigate before retrying. (`-I` sends HEAD; if the
   server does not answer it, use `curl -k -s -D - -o /dev/null` instead.)

The staged file holds the TSIG secret (mode 0600 in the 0700 data folder).
Delete it after the copy (`rm /dockerdata/mooring/data/staged/dhcpd.conf`)
unless you want it for comparison.

## 10. Upgrading from leg 8b (needs Dan's go at each step)

No new variable is required. `MOORING_AUDIT_RETENTION_DAYS` is optional
(§8b; unset means 365 days). The new `compose.yml` passes it to the API and
mounts `helper-run` read-only in the API. At its first start the new API
applies database migration 0005 (audit rows gain a count and a remote
count, for the 401 aggregate). Back up the data folder first: a rollback
puts that backup back rather than running 8b on the migrated database.

From leg 9a on, revisions are stored with model_version 2. Once the
upgraded API has written one, rolling the binary back to an earlier version
needs the data backup taken in this section's backup step (the older binary
refuses version-2 revisions). To enable the site profile, set
`MOORING_PROFILE=ns10` in `.env` (optional; without it no ns10 checks run).
This needs the `compose.yml` from this version, which passes the variable to
the API (copy `deploy/compose.yml` to the host as in step 5 below).

1. On the laptop: `deploy/build.sh`; record the four last lines (§2).
2. Deliver both images and check both IDs (§10a step 2).
3. On ns10, back up the data folder and keep the old files:

       cd /dockerdata/mooring
       # The old 8b compose.yml has no depends_on: first check that
       # GET /v1/deployments shows no `running` deployment, then stop the
       # API alone and only then the rest.
       docker compose stop mooring-api
       docker compose stop
       rm -f data/staged/dhcpd.conf
       cp -a data "data.bak-<old version>"
       cp -p compose.yml compose.yml.8b; cp -p .env .env.8b

4. Edit `.env`: set the new `MOORING_VERSION`. Add
   `MOORING_AUDIT_RETENTION_DAYS=<days>` only if Dan wants other than 365.
5. From the laptop:

       scp deploy/compose.yml <host>:/dockerdata/mooring/compose.yml

6. `docker compose up -d`, then `docker compose ps`: both containers
   healthy or running; `docker compose logs mooring-api` shows no ERROR.
7. Check: an empty-draft validate as in §10a step 7 (`"ok": true`), and
   `GET /v1/drift` shows `"drift": false` (it can now be false where 8b
   said true, for a layout-only difference; §8b). Nothing is restarted.

Rollback, from `/dockerdata/mooring`:

    docker compose down
    mv /dockerdata/mooring/data "/dockerdata/mooring/data.new-$(date +%Y%m%dT%H%M%S)"
    cp -a "/dockerdata/mooring/data.bak-<old version>" /dockerdata/mooring/data
    cp -p compose.yml.8b compose.yml; cp -p .env.8b .env
    docker compose up -d

As in §10a: the moved-aside `data.new-<stamp>` holds the secret (keep it in
the 0700 project directory, delete only with Dan's go), and deployments or
reconciles recorded under the new version are dropped, so check
`GET /v1/live` and decide with Dan (restore a backup or adopt). Keep the 8b
images until the upgrade is accepted.

## 10a. Upgrading from leg 8a (needs Dan's go at each step)

1. On the laptop: `deploy/build.sh`; record the four last lines (§2).
2. Deliver both images in one go and check both IDs (§3):

       docker --context default save mooring-api:<version> mooring-helper:<version> | ssh <host> docker load
       docker image inspect -f '{{.Id}}' mooring-api:<version> mooring-helper:<version>   # on the host

3. On ns10, back up the data folder (it holds the secret; keep it in the
   0700 project directory) and keep the old `compose.yml` and `.env`:

       cd /dockerdata/mooring
       docker compose stop
       rm -f data/staged/dhcpd.conf
       cp -a data "data.bak-<old version>"
       cp -p compose.yml compose.yml.8a; cp -p .env .env.8a

4. Edit `.env`: set the new `MOORING_VERSION`, and add
   `MOORING_DOCKER_GID` (`getent group docker | cut -d: -f3`) and
   `MOORING_TARGET` (`isc-dhcpd`). `MOORING_TARGET_STOP_S` is optional: dhcpd
   ignores SIGTERM, so each restart waits for Docker's stop timeout and costs
   about 10 s of DHCP outage; a smaller value shortens it. Range: 1 to 49
   (it must stay below `MOORING_HELPER_TIMEOUT_S` − 10 = 50, or
   mooring-helper refuses to start, naming both); unset (empty) means
   Docker's 10 s. compose passes it to both containers, so the API's
   deployment budget matches. Dan picks the value.
5. From the laptop:

       scp deploy/compose.yml <host>:/dockerdata/mooring/compose.yml

   The `/config` mount is now read-write, and the helper is new. The config
   folder must be writable by UID 1000 and the live `dhcpd.conf` owned by
   UID 1000 (check as in §4 step 5); with another owner every deployment
   fails at step `backup`. A different group is fine through `group_add`.
6. `docker compose up -d`, then `docker compose ps`: both `mooring-api` and
   `mooring-helper` must be healthy or running.
7. Check the chain with a validation on an empty draft (`GET /v1/draft`
   shows `"changes": []`; a 409 `not_imported` means §7's import is not done
   yet):

       curl -k -s -X POST -H @$HOME/.mooring-auth https://<addr>:18443/api/v1/draft/validate

   `"ok": true` shows the API reaches the helper and the helper reaches
   Docker and the `dhcpd -t` exec. 503 `helper_unavailable` means a link is
   broken (`docker compose logs mooring-helper`). Nothing is restarted.

Rollback, from `/dockerdata/mooring`:

    docker compose down
    mv /dockerdata/mooring/data "/dockerdata/mooring/data.new-$(date +%Y%m%dT%H%M%S)"
    cp -a "/dockerdata/mooring/data.bak-<old version>" /dockerdata/mooring/data
    cp -p compose.yml.8a compose.yml; cp -p .env.8a .env
    docker compose up -d

The moved-aside `data.new-<stamp>` holds the secret (the database): keep it
in the 0700 project directory and delete it only with Dan's go. The 8a image
stays on the host until the upgrade is accepted.

Rolling back the data drops deployments recorded under the new version, so
the live file may be newer than the 8a data: `GET /v1/live` may then show
`base.equal: false`. Check `GET /v1/live` and decide with Dan: restore a
backup (the `dhcpd.conf.mooring-*` files next to the live file stay; install
one as in §8's `restore_failed` recovery) or adopt the live file (§9 step 7).

## 11. Upgrade (other versions; needs Dan's go)

Build, deliver and check the IDs as above (three images from leg 9b on),
then:

    docker compose stop
    rm -f /dockerdata/mooring/data/staged/dhcpd.conf   # the secret stays out of the copy
    cp -a /dockerdata/mooring/data "/dockerdata/mooring/data.bak-<old version>"
    # if deploy/compose.yml changed since the running version, keep the old one
    # and copy the new one from the laptop as in §10 step 5:
    cp -p compose.yml compose.yml.<old version>
    # set the new MOORING_VERSION in .env
    docker compose up -d
    docker compose ps                    # healthy

First upgrade to leg 9b (needs Dan's go at each step): compose creates the
new volume `leases-run` itself, and the new third service needs:

1. Copy the new `deploy/compose.yml` (keep the old one as above).
2. Add `MOORING_API_PIN` to `.env` (the pin of the API certificate, §6; the
   certificate survives the upgrade, so it can be computed before the
   upgrade) and optionally `MOORING_LEASE_HISTORY_DAYS`,
   `MOORING_DRIFT_SAFETY_POLL` (`on` default, or `off`) and
   `MOORING_DRIFT_SAFETY_POLL_S` (default 60, accepted 60 to 120; the API
   refuses to start with anything else). A drift check that fails (at start-up or after a change) is retried at the next safety-poll tick; with `MOORING_DRIFT_SAFETY_POLL=off` it is retried only at the next change of the file or the end of the next deployment.
3. Deliver and compare all three images (§3).
4. After `docker compose up -d`, create the leases token and write
   `.env.leases` (§5), then `docker compose up -d mooring-leases`.

Rollback:

    docker compose stop
    mv /dockerdata/mooring/data "/dockerdata/mooring/data.new-$(date +%Y%m%dT%H%M%S)"   # holds the secret; delete only with Dan's go
    cp -a "/dockerdata/mooring/data.bak-<old version>" /dockerdata/mooring/data
    # if compose.yml was replaced, put the old one back
    cp -p compose.yml.<old version> compose.yml
    # set the old MOORING_VERSION in .env
    docker compose up -d

Rolling back the data drops any adopts recorded under the new version;
`GET /v1/live` then shows `base.equal: false`. Backups of the data folder
hold the secret (the database): keep them in the 0700 project directory.

Keep the old image until the upgrade is accepted.

### Upgrade to leg 15b-1 (event publisher)

The helper image gains the event publisher; `docker compose up -d` recreates
the helper. Needs Dan's go at each step.

1. Copy the new `deploy/compose.yml` and keep the old one as above: it
   changes the helper's `command` (`run`), adds the environment settings
   `MOORING_HELPER_EVENTS_SOCKET` and `MOORING_HELPER_STATE_DIR`, and the
   volume `helper-state` (compose creates it).
2. No `.env` change.
3. Deliver and compare the images (§3), set the new `MOORING_VERSION`,
   `docker compose up -d`.
4. Check: `docker compose ps` shows the helper `(healthy)` (allow up to a
   minute). `docker compose exec mooring-helper /mooring-helper events --after 0`
   prints a `no-cursor` gap and, after the next dhcpd start, `dhcpd-started`.
   A dhcpd start before the publisher's first run is not replayed. Without
   `--follow` the command stops after 2 s without an event and prints one
   summary line on stderr: `events: stopped after 2s idle, N printed, last
   seq S (use --follow to keep reading)`.

Rollback: as above (old compose.yml, old `MOORING_VERSION`,
`docker compose up -d`). Removing the new volume is optional, the old helper
ignores it: `docker volume rm mooring_helper-state` (after `docker compose
down`).

Troubleshooting: since leg 20 the helper heals damaged state by itself. A damaged
`cursor.json` is renamed to `cursor.json.corrupt` and the events show a `cursor-corrupt` gap; a
damaged spool is moved to `spool.corrupt` (one copy kept, an older one is replaced), a new spool
starts with a `spool-corrupt` gap, and the API reports a `spool-reset` gap. Damage found later,
while the helper reads its spool, makes `publish-events` move the spool to `spool.corrupt` itself and
restart on purpose (ERROR `spool damaged while streaming`); the new spool starts with a
`spool-corrupt` gap (leg 21). Cursor and spool damage are both logged at
ERROR (`docker compose logs mooring-helper`). The copies are for diagnosis only and may be
deleted. If `publish-events` still crash-loops (`child exited` in the logs), the error is not
damage (for example permissions or a full disk): fix that cause.

The helper is unhealthy (`docker compose ps`) when Docker or the dhcpd container cannot be
inspected for 2 minutes; the API then shows the gate as `events-unavailable` with the reason in
`GET /api/v1/dhcp-events` → `subscriber.last_error`.

### Upgrade to leg 15b-2 (API reads the events)

Needs leg 15b-1 (the helper's events socket) installed first. The API
subscribes to `events.sock`, stores the events (`GET /v1/dhcp-events`) and
derives the dhcpd-ready gate from them. Migration 0011 adds the events table.
Needs Dan's go at each step.

1. Stop and keep a copy of the data, as in the generic upgrade above:

       docker compose stop
       rm -f /dockerdata/mooring/data/staged/dhcpd.conf
       cp -a /dockerdata/mooring/data "/dockerdata/mooring/data.bak-<old version>"

2. Keep the old files: `cp -p compose.yml compose.yml.<old version>` and
   `cp -p .env .env.<old version>`. Copy the new `deploy/compose.yml` from the
   laptop (§10 step 5): it adds
   `MOORING_HELPER_EVENTS_SOCKET: /run/mooring/events.sock` to `mooring-api`.
3. No `.env` change besides the new `MOORING_VERSION`. Deliver and compare the
   images (§3), then `docker compose up -d` and `docker compose ps` (healthy).
4. Check:
   - `GET /v1/dhcp-events?limit=5` lists the helper's events.
   - `GET /v1/drift`: `dhcpd.gate.open` is true while dhcpd runs, drift is
     false and no deployment is running.
   - `dhcpd.state` may stay `loaded` with an empty `loaded_at` until dhcpd's
     next start.

Without `MOORING_HELPER_EVENTS_SOCKET` the API logs a warning at start and the
gate stays closed with reason `events-unavailable`.

Rollback: as in this section's rollback above, with the data restore.
Migration 0011 makes the old build refuse the new database, so the data folder
must be restored from `data.bak-<old version>` (move the new one aside, copy
the backup back), put back `compose.yml.<old version>` and `.env.<old
version>`, then `docker compose up -d`. The events stored since the upgrade
are lost; the helper keeps its spool, so the next upgrade replays what it
still holds.

### Upgrade to leg 15c (change history)

The API records every applied change in a searchable history
(`GET /v1/history`). Migration 0012 adds the history table, so a rollback
needs the data backup. Needs Dan's go at each step.

1. Stop and keep a copy of the data:

       docker compose stop
       rm -f /dockerdata/mooring/data/staged/dhcpd.conf
       cp -a /dockerdata/mooring/data "/dockerdata/mooring/data.bak-<old version>"

2. Keep the old files: `cp -p compose.yml compose.yml.<old version>` and
   `cp -p .env .env.<old version>`.
3. Deliver and load the new images (§3) and compare them.
4. Copy the new `deploy/compose.yml` from the laptop (§10 step 5): it passes
   `MOORING_HISTORY_DAYS` (optional in `.env`; days kept, default 180,
   accepted 30 to 3650). Set the new `MOORING_VERSION` in `.env`.
5. `docker compose up -d`, then `docker compose ps`.
6. Check:
   - All three containers are up and healthy.
   - `GET /v1/history?limit=5` answers 200 and, once the background backfill
     has run, lists past deployments with the reason "recorded before the
     change history existed (backfill)".

Rollback: stop, move the new data folder aside and copy
`data.bak-<old version>` back (migration 0012 makes the old build refuse the
new database), put back `compose.yml.<old version>` and `.env.<old
version>` and the old images, then `docker compose up -d`. The history
recorded since the upgrade is lost.

### Upgrade to leg 15d (DNS reconciliation)

The API checks the DNS records of reserved hosts against the zone primaries
(`GET /v1/dns`, `GET /v1/dns/findings`). Migration 0013 adds the DNS tables, so
a rollback needs the data backup taken before the upgrade. Writes stay off
after the upgrade: Mooring only reads and reports until Dan turns them on.
Needs Dan's go at each step.

1. Stop and keep a copy of the data:

       docker compose stop
       rm -f /dockerdata/mooring/data/staged/dhcpd.conf
       cp -a /dockerdata/mooring/data "/dockerdata/mooring/data.bak-<old version>"

2. Keep the old files: `cp -p compose.yml compose.yml.<old version>` and
   `cp -p .env .env.<old version>`.
3. Deliver and load the new images (§3) and compare them.
4. Copy the new `deploy/compose.yml` from the laptop (§10 step 5): it passes
   `MOORING_DNS_WRITES`, `MOORING_DNS_SWEEP_HOURS` and `MOORING_DNS_PORT`
   (all optional in `.env`, see §4 step 3). Set the new `MOORING_VERSION`
   in `.env`; leave `MOORING_DNS_WRITES` unset (off).
5. `docker compose up -d`, then `docker compose ps`.
6. Probe the zones (needs Dan's go, read-only, §8c):

       docker compose exec mooring-api /mooring-api dns-probe

7. Read `GET /v1/dns` (writes `off`, zones listed) and `GET /v1/dns/findings`
   and review what Mooring would write or remove.
8. When Dan agrees (needs Dan's go): set `MOORING_DNS_WRITES=on` in `.env` and
   restart the API: `docker compose up -d mooring-api`.

Rollback: stop, move the new data folder aside and copy
`data.bak-<old version>` back (migration 0013 makes the old build refuse the
new database), put back `compose.yml.<old version>` and `.env.<old
version>` and the old images, then `docker compose up -d`. Findings recorded
since the upgrade are lost; DNS records Mooring already wrote stay in the
zones.

### Upgrade to leg 15e (watches and lifecycle)

The API tracks when each reserved host last got a DHCPACK, marks hosts stale
and can delete long-gone reservations (`GET /v1/lifecycle`,
`/v1/watches`, `/v1/settings/lifecycle`, `/v1/notifications`). Migration 0014
adds the watch, lifecycle and notification tables, so a rollback needs the
data backup taken before the upgrade. Needs Dan's go at each step.

1. Stop and keep a copy of the data:

       docker compose stop
       rm -f /dockerdata/mooring/data/staged/dhcpd.conf
       cp -a /dockerdata/mooring/data "/dockerdata/mooring/data.bak-<old version>"

2. Keep the old files: `cp -p compose.yml compose.yml.<old version>` and
   `cp -p .env .env.<old version>`.
3. Deliver and load the new images (section 3) and compare them.
4. Copy the new `deploy/compose.yml` from the laptop (section 10 step 5).
   There are no new environment variables; set the new `MOORING_VERSION`
   in `.env`.
5. `docker compose up -d`, then `docker compose ps`.
6. The first start seeds tracking for every reservation: `GET /v1/lifecycle`
   lists them as `never_seen` until the next DHCPACK of each host.
7. Automatic deletion stays off (`delete_enabled` is false). Turning it on
   (`PATCH /v1/settings/lifecycle`) needs Dan's go.

Rollback: stop, move the new data folder aside and copy
`data.bak-<old version>` back (migration 0014 makes the old build refuse the
new database), put back `compose.yml.<old version>` and `.env.<old
version>` and the old images, then `docker compose up -d`. Last-seen data,
watches and notifications recorded since the upgrade are lost.

Since leg 17e `/v1` answers 410; an older client can be served for one rollback by setting `MOORING_LEGACY_V1=1` in `.env` and recreating the API container.

### Upgrade to leg 26 (helper progress signal)

The helper now notices a log or event stream that hangs, and reports a
follower that is stuck. There is no migration. All three images change. dhcpd
is not restarted. Needs Dan's go at each step.

1. Keep the old files: `cp -p compose.yml compose.yml.<old version>` and
   `cp -p .env .env.<old version>`.
2. Deliver and load the new images (section 3) and compare them.
3. Copy the new `deploy/compose.yml` from the laptop (section 10 step 5).
   Set the new `MOORING_VERSION` in `.env`. Two variables are new and
   optional: `MOORING_HELPER_QUIET_CHECK` and `MOORING_HELPER_QUIET_CHECK_S`
   (section 4).
4. `docker compose up -d`, then `docker compose ps`: the helper is healthy.
5. `GET /v1/dhcp-events?limit=5` shows that the API is connected.

Rollback: put back `compose.yml.<old version>`, `.env.<old version>` and the
old images, then `docker compose up -d`. To turn off only the timer, set
`MOORING_HELPER_QUIET_CHECK=off` in `.env` and run `docker compose up -d`.

### Upgrade to leg 27b (preserved copies)

Deployments can be preserved: a complete copy on disk that no clean-up
removes (§8a). Migration `0020` adds its table, so the data backup of section
11 is needed for a rollback. `compose.yml` is unchanged; dhcpd is not
restarted. Needs Dan's go at each step.

1. Deliver and load the new images (section 3) and compare them.
2. `docker compose stop`, then back up the data folder as in section 11.
3. Set the new `MOORING_VERSION` in `.env`, `docker compose up -d`, then
   `docker compose ps`: all healthy.
4. Check: **Operations > Deployments** shows **Preserved** with "Nothing
   preserved yet.", and `GET /v1/preserved` answers 200.

Rollback: as in section 11, with the data backup and the old images. Copies
made meanwhile stay as folders in the set-aside data folder.

### Upgrade to leg 27c (deployment retention)

Old deployments and their backup files are now removed (§8a, Deployment
retention). Migration `0021` changes the database, so the data backup of
section 11 is needed for a rollback. `compose.yml` is unchanged; dhcpd is not
restarted. Needs Dan's go at each step.

**The clean-up runs at the first start**, and what it removes is gone. Before
the upgrade:

- Count on the list in **Operations > Deployments** what is due under the
  default rules: older than 30 days, except the current one and the 10 applied
  ones before it, and everything older than 6 months.
  (`GET /v1/deployments/retention` gives this number only once 27c runs.)
- Preserve the current state: **Preserve current deployment**.

1. Deliver and load the new images (section 3) and compare them.
2. `docker compose stop`, then back up the data folder as in section 11.
3. Set the new `MOORING_VERSION` in `.env`, `docker compose up -d`, then
   `docker compose ps`: all healthy.
4. Check: the `deployment removed by retention` lines of the API's log match
   the count made before, and **Operations > Deployments** shows **Clean up
   now**.

Rollback: as in section 11, with the data backup and the old images. The data
backup does not bring back removed backup files of the config folder.

### Upgrade to leg 29 (durable operations)

Migrations `0022` and `0023` change the database, and DBOS adds its own tables
to `mooring.db`, so the data backup of section 11 is needed: a rollback
restores it. `compose.yml` is unchanged; dhcpd is not restarted. No `DBOS_…`
environment variable may be set for the API, or it refuses to start.

### Upgrade to leg 32 (deployments and restores as operations)

No migration, and `compose.yml` is unchanged; dhcpd is not restarted. Take
the data backup of section 11 all the same.

- Before stopping the old version, check that no deployment is `running`
  (`GET /v1/deployments?limit=1`) and no change set is `running` or
  `needs_attention` (`GET /v1/operations`).
- Before a rollback, answer every deployment that waits for an answer: the
  older version neither shows the question nor refuses changes because of
  it. If it then deploys or adopts, a later upgrade closes the old question
  by itself, without touching the file.

### Upgrade to leg 31 (change sets)

No migration, and `compose.yml` is unchanged; dhcpd is not restarted. Take
the data backup of section 11 all the same.

- The version before leg 31 does not wait for a deployment that runs in the
  background (#266): before stopping it, check that none is `running`
  (`GET /v1/deployments?limit=1`).
- Before a rollback, answer or let end every change set that is `running` or
  `needs_attention` (`GET /v1/operations?kind=change-set`): the older version
  neither runs nor shows them.

### Upgrade to leg 30 (DNS records of stale hosts)

Migration `0024` changes the database, so the data backup of section 11 is
needed: a rollback restores it. `compose.yml` is unchanged; dhcpd is not
restarted.

## 12. Uninstall (needs Dan's go)

`docker compose down`. The data folder (`/dockerdata/mooring/data`) is kept;
remove it by hand only if the data is no longer wanted. Remove the images with
`docker image rm mooring-api:<version> mooring-helper:<version>` if they are
no longer wanted.

## 13. Web UI

The API serves the web UI on the same address and port: `https://<host>:<port>/`
(for example `https://ns10:18443/`). It opens on the login page.

**Trust the self-signed certificate.** First check that the certificate is the
one Mooring created: the fingerprint from step 4.7 must match what the browser
shows for the page (or the `openssl s_client` command in step 4.7). Then import
`tls.crt` from the data volume (`/dockerdata/mooring/data/tls.crt`; copy it to
the laptop) into the operating system's trust store:

- macOS: Keychain Access, import into System, open the certificate, Trust,
  Always Trust.
- Linux: copy it to `/usr/local/share/ca-certificates/mooring.crt` and run
  `sudo update-ca-certificates`. Firefox has its own store: Settings,
  Privacy & Security, Certificates, View Certificates, Authorities, Import.
- Windows: `certmgr.msc`, Trusted Root Certification Authorities, import.

Until it is trusted the browser warns; do not click through unless the
fingerprint matched.

**Log in** with an API token (§5). The token is not stored in the browser; the
server sets a session cookie, valid for 30 minutes idle and 12 hours in all.
When it expires a login overlay appears over the page and the page is kept.

**Log out** with the button in the header; the session ends and the browser
returns to the login page.

## Behind a reverse proxy

Mooring can sit behind a reverse proxy (Pangolin) on its own hostname(s).
Not set on ns10 yet: Dan switches it on.

- In `compose.yml` set
  `MOORING_ALLOWED_ORIGINS=https://mooring.apps.homelab.org,https://mooring.dcrouter.org`
  (the browser origins besides Mooring's own that may log in and write with
  the session cookie) and `MOORING_TRUSTED_PROXIES=<the proxy's address or CIDR>`
  (only that peer's `X-Forwarded-For`, `-Proto` and `-Host` are believed).
- The proxy target is `https://<ns10>:18443` with Mooring's self-signed
  certificate: trust it, or skip verification for that one target.
- Set the proxy's read timeout for this route to at least 180 s (deploys
  wait for dhcpd) and do not buffer `text/event-stream`.
- Pangolin: protect the UI with its sign-in and add a rule that passes
  `/api/*` through without it (bearer clients: mooring-leases, curl,
  Postman). Mooring keeps its own token login. The API root is `/api/v1`
  (`/v1` answers 410 since leg 17e).
