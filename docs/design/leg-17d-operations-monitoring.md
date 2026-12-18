# Leg 17d: Operations and monitoring — notes

Status: **built 2026-12-18**, Dan's go of 2026-12-18 covers plan, build, merge and ns10 deploy
("17d-17e, then 18b. Plan, implement, merge and deploy without asking").
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) §2 G11, G14;
§4.2 "Long requests"; §4.6; §4.7 Instance; §6 row 17d.
Plan: [`../plans/leg-17d-operations-monitoring.md`](../plans/leg-17d-operations-monitoring.md).
Backlog: B-166. Branch `leg/17d-operations-monitoring` from main 7f7f9e6.

## 1. Scope

| Part | Backend | UI |
| --- | --- | --- |
| Deploy progress | deploy, restore and restart answer `202` when asked (ruling 1); steps and result as SSE events and in `GET /v1/deployments/{id}` | Deploy console: steps, diff, live log |
| Live log | helper fans out every masked dhcpd log line; API ring, SSE `log-line`, `GET /v1/log` | Monitoring › Live log |
| Instance | `GET /v1/instance` (PTR of the server's address at the authoritative server) | header shows the FQDN |
| Areas | — | Operations › Revisions (list on `GET /v1/revisions`); Monitoring › Live log as first tab |

Out of scope: 17e (export, second set, `/v1` retirement, removal of old pages); 18b.

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **202 on request, not always.** `POST /v1/deployments`, `POST /v1/deployments/{id}/restore`
   and `POST /v1/dhcpd/restart` answer `202 Accepted` when the request carries
   `Prefer: respond-async` (RFC 7240); without it they block and answer as today. The web UI
   always sends it. Why: `moor.sh`, Postman and ~all Go tests use the blocking form; an
   always-202 change would break every client at once for no gain on the LAN. Behind Pangolin
   a blocking client still needs the proxy timeout of §4.2 (`deploy/README.md` keeps it).
   Response header `Preference-Applied: respond-async` on a 202.
2. **What is synchronous.** Every refusal decided before the deployment row exists (412, 428,
   409 `empty_draft` / `draft_not_empty` / `drift` / `already_current` / `deployment_running`,
   404, 503 `helper_unavailable`, 422 refusals of `prepare`) is answered synchronously exactly
   as today. The 202 is sent once the row is recorded (`running`): body = the deployment view,
   `Location: /v1/deployments/{id}`, no `ETag` (the draft head changes only when it ends; the UI
   re-reads `GET /v1/draft`).
3. **Pipeline split.** `draft.Pipeline` gains `BeginDeploy` / `BeginRestore` / `BeginRestart` returning a
   `*Run` (`Row` the recorded row; `Wait() (store.Deployment, error)`). `Begin*` runs prepare
   synchronously and starts install on a goroutine with `context.WithoutCancel`; the deploying
   flag is held until install ends. `BeginRestart`'s run yields a `RestartResult`. `Deploy` / `Restore` / `Restart` become `Begin*` + `Wait` (behaviour
   unchanged, every existing test stays green untouched).
4. **Steps.** `deploy.Deployer` gains `OnStep func(step, state string)`; `state` is `start`,
   `ok` or `failed`. Install reports `test`, `backup`, `install`, `restart`, `wait-ready`
   (existing `Step*` constants) and, on a failure after the file was replaced, `restore`.
   The pipeline adds `record` (adopt/rollback) and, for a record-only deployment, only
   `record`. The API publishes each as SSE `deploy-step`
   `{id, kind: "deployment"|"restart", step, state, at}` and keeps the steps of the last 20
   operations in memory; `GET /v1/deployments/{id}` adds `steps: [{step, state, at}]` when
   known (absent after an API restart or for older rows; never stored in the database).
5. **Result event.** When the run ends, SSE `deploy-result`
   `{id, kind, status, http_status, body}` where `body` is exactly what the blocking call
   would have answered (the deployment view, or the problem document) and `http_status` its
   status. One mapping function serves both forms, so the two can never disagree.
6. **First ACK.** After a deployment or restart that restarted dhcpd and reached `wait-ready`,
   the next stored `dhcpack` event (via `dhcpsub.Subscriber.OnEvent`) whose time is after the
   restart publishes `deploy-step` `{step: "first-ack", state: "ok"}` for that operation and
   adds it to its steps. Only the newest such operation waits; none after 10 minutes. No
   timer loop: a waiting entry is dropped lazily on the next event or the next operation.
7. **Restart operation.** `POST /v1/dhcpd/restart` with the header answers `202`
   `{id, kind: "restart", status: "running", started}` with `Location: /v1/dhcpd/restarts/{id}`;
   the id is a UUIDv7. `GET /v1/dhcpd/restarts/{id}` answers `{id, kind, status, started,
   finished?, steps, result?}` from the same in-memory ring (404 `not_found` when unknown).
   Steps `restart`, `wait-ready`, `first-ack`.
8. **Raw log in the helper.** The follower calls a new `OnLine func(ts time.Time, msg string)`
   for every log line it reads past the cursor (recognised or not). The events server keeps the
   last 500 masked lines (`helperproto.Mask`, cut to 512 bytes) in a ring and serves a second
   op on the same socket: `{"op":"log"}` streams the ring then each new line as
   `{"time","line"}` JSON lines plus the existing heartbeat. A slow client that falls 1000
   lines behind is dropped (it reconnects). Lines are not spooled to disk (the live log is a
   view, not a record; recognised events keep their own durable stream).
9. **Raw log in the API.** A `logsub` subscriber (same back-off as `dhcpsub`) reads `op: log`,
   masks again with the API's known secrets, keeps the last 1000 lines in memory (dedup by
   time+line on reconnect), publishes SSE `log-line` `{time, line}`, and
   `GET /v1/log?limit=&before=` pages the ring newest first with the cursor `page` object of
   §4.1 (`total`, `next`). When the helper events socket is not configured: `503
   helper_unavailable`.
10. **Instance.** `GET /v1/instance` → `{label, fqdn, fqdn_source, address, resolved_at,
    reason?}`. `label` = first DNS name in `MOORING_TLS_HOSTS`, else the host name. Address =
    the deployed model's global `server-identifier` if it is an IPv4 literal, else the first
    IP literal in `MOORING_TLS_HOSTS`. The PTR is queried (`dnsclient.Query`, type PTR) at the
    server of the zone that covers the address's reverse name in the deployed model (as
    `dnsrec` finds it), with the zone's key. `fqdn_source`: `ptr` or `label` (then `reason`
    says why: no address, no reverse zone, query failed, no PTR). Resolved at start and after
    each applied deployment or restore (pipeline `OnApplied`), never on a timer; SSE
    `instance` `{}` when it changes.
11. **UI.** `/deploy` becomes the console: the existing diff/validate/deploy panel, then while
    running a step list (from `deploy-step`, falling back to `GET /v1/deployments/{id}` after a
    reload) and a live log pane (`log-line`); the final `deploy-result` renders through the
    existing `DeployResult`. `/monitoring/log` lists `GET /v1/log` (newest first, pager by
    cursor) and prepends `log-line` events while on page 1; a pause button stops prepending.
    `/operations/revisions` lists `GET /v1/revisions` (id, cause, summary, created) with a
    link to `/deployments` rows that installed it. Header: `fqdn` from `/v1/instance`, else
    `location.hostname` as today, title attribute names the source. The restart button (15b-3)
    uses the 202 form and shows the same steps.
12. **Tests.** Go: unit tests per part; the blocking forms keep their tests untouched; new
    tests for 202 (row recorded, events, result body equals the blocking body for applied,
    `dhcpd_test_failed`, `deploy_failed`), restart 202, log ring and paging, instance
    sources. e2e (`deploy/e2e/proxy_test.go`): nginx with `proxy_read_timeout 30s`, a
    deployment through the proxy with `Prefer: respond-async` while the fake/real dhcpd restart
    takes longer than 30 s is not needed: the test asserts 202 within 2 s and the
    `deploy-result` on `/api/v1/events` through the proxy. Playwright: deploy through the
    console shows `test` … `wait-ready` steps and at least one log line.

## 3. Open questions for Dan (answered by Claude's calls above; correct on return)

- Ruling 1 (202 only with `Prefer: respond-async`).
- Ruling 8 (raw log not durable).
- Ruling 10 (server address from `server-identifier` or the TLS host list).

## 4. Results

- Built 2026-12-18: tasks 1–6 on sonnet, a fix round and a review fix wave on sonnet; leg 17e
  planned in parallel by one opus subagent at Dan's request. Tally: sonnet 10, opus 1.
- The controller (Opus) also made five small fixes itself before Dan pointed it back to sonnet:
  an async restart cancelled by its request; a 10 s cache of the known secrets for log masking;
  the console reads the steps reported before the 202; the hub no longer drops a subscriber for
  a burst of log lines (`Lossy` events, buffer 256); duplicate step rows (`each_key_duplicate`).
- Found by the e2e tests: the hub dropped the event stream during the restart's log burst
  (the result never reached the console); in the e2e setup a dhcpd container restart changes
  the host network and Chrome drops the stream (fixed by a log catch-up on reconnect).
- Whole-branch review: 0 critical, 2 important (a panic in `Begin*` left the deploying flag
  set; the log seq restarted with the API), 6 minor; all fixed but two, deferred to the backlog:
  a subscriber full of log lines is still dropped by the next normal event; after an install
  panic the result says `failed` where the row may say `interrupted`.
- Gate green; `TestEndToEndProxyAsyncDeploy` and `TestEndToEndWebUI` (16 Playwright specs) pass.
