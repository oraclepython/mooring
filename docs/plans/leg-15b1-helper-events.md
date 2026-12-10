# Leg 15b-1 plan: helper event generator

Notes and rulings: `docs/design/leg-15b-event-generator.md`. Design:
`docs/design/2026-12-08-dns-lifecycle-design.md` §4. Branch
`leg/15b1-helper-events` from main 8c9dac4. Sonnet implementers, sonnet
reviews, controller verifies each task; gate `scripts/gate.sh` green.

## Global constraints

- Event JSON (wire and spool, one object per line):
  `{"seq":N,"id":"<RFC3339Nano>-<16 hex>","type":"<type>","time":"<RFC3339Nano UTC>","source":"log|docker|publisher","ip":"","mac":"","name":"","line":"<masked, ≤512 bytes>","detail":{…}}`
  (empty fields omitted; `detail` only where a type defines it).
- Types: `dhcpack`, `dhcprelease`, `decline`, `abandoned`, `no-free-leases`,
  `ddns-update`, `ddns-failure`, `dhcpd-started`, `dhcpd-config-error`,
  `dhcpd-died`, `gap`. Nothing else is an event.
- `gap.detail` = `{"start":…,"end":…,"reason":"no-cursor|container-recreated|log-rotated|docker-events|spool-overflow"}`;
  `dhcpd-died.detail` = `{"exit_code":N}`.
- Helper state lives in `/var/lib/mooring-helper` (volume `helper-state`);
  events socket `/run/mooring/events.sock` (mode 0660, helper GID, same peer
  check as helper.sock).
- The publisher never takes the deployment lock and never writes to Docker.

## Tasks

1. **Event parsing** (`internal/dhcpevent`, new): `Parse(ts time.Time, msg
   string) (Event, bool)` for every log type; format strings checked with
   `strings(1)` on the pinned image; tests on `testdata/ns10-dhcpd.log` (moved
   or referenced) and built lines.
2. **Spool and cursor** (`internal/dhcpevent`): append with `seq`, read
   after `seq`, retention (7 days / 100 000), oldest seq, restart-safe; cursor
   file atomic.
3. **Follower** (`internal/dhcpevent` + `internal/helperproto/docker.go`):
   follow the log (`follow=1`) and Docker events for the target; resume rule
   and gaps (ruling 15b-5); dedupe; write to the spool.
4. **Events socket** (`internal/dhcpevent` server + `helperproto` client
   `Subscribe`): replay after `seq`, then live; `spool-overflow` gap; peer
   check; connection closed without request is silent.
5. **Modes and packaging** (`cmd/mooring-helper`, `deploy/`): `serve`,
   `publish-events`, `run` (supervisor), `healthcheck`, usage exit 2;
   Dockerfile `CMD ["run"]` + `HEALTHCHECK` + state dir; compose `command`,
   volume `helper-state`; README §11 upgrade note; e2e: helper healthy, a
   target restart yields `dhcpd-started` on the events socket.

## Review focus

1. No silent loss: every way the publisher can miss log lines or Docker
   events ends in a `gap` event (restart without cursor, recreated
   container, rotated log, dropped event stream, spool overflow).
2. Restart-safe: kill the publisher at any point, restart it: no duplicate
   `id`s delivered as new `seq`s, no lost lines when continuity holds.
3. A dead child makes the helper unhealthy; `serve`'s deploy path behaves
   exactly as before.
4. No secret reaches an event (masking), no unbounded memory or disk.
