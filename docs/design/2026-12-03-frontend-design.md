# Mooring: web front end (architecture directives)

Status: **approved by Dan, 2026-12-03.** Branch `design/frontend`.
This document is binding for every front-end leg once approved; a fresh
session reads it together with the architecture
(`2026-11-19-mooring-design.md`), which it amends (§9 below).

Marks as in the architecture: **(Dan)** decided by Dan in the 2026-12-03
session, **(Claude's call)** proposed by Claude, open to Dan's correction.

## 1. Intent

Today Mooring is used only through curl and Postman: a browser cannot send
the bearer token (backlog B-058). Dan wants an actual web front end, up **as
soon as possible** (Dan), from which he can do **any and all operations the
API allows**: globals, zones, keys, subnets, pools, ranges, reservations and
every other region, staging, testing and deploying (Dan).

## 2. Directives (binding)

- **D1. Business logic lives in the backend, always; never in the front end
  (Dan).** The UI builds requests, shows responses (results, effects,
  warnings, problem details, diffs) and hands decisions to the user. It
  never validates values beyond what an input type gives for free, never
  merges, orders, retries or reinterprets operations, never computes
  effects or diffs. If the UI needs something the API cannot answer, the
  answer is a backend feature first (as D4 below), never front-end logic.
  Test: everything the UI does, curl could do with the same requests.
- **D2. Full parity with the API (Dan).** Every resource and operation in
  `/v1` (arch §8.2) gets a screen or an action, including shared networks,
  groups, classes and subclasses, failover peers, conditional and event
  blocks with expressions, comments, option spaces and definitions, the site
  profile, revisions, deployments, restore, drift, reconcile and export.
  Exceptions, both Claude's calls: import (`POST /v1/import`) runs once per
  install and stays a curl step; token creation and deletion are container
  CLI commands (`mooring-api token …`), not API routes, so they stay CLI.
  Export (`GET /v1/export`) is a file download.
- **D3. Multi-step operations run as one batch (Dan).** "Resilient
  execution" of an operation with two or more steps is the backend's batch
  (`POST /v1/draft/batch`, arch §8.4): every step checked, L3 on the final
  state, all or nothing, one draft revision. The UI offers an **operation
  builder** (§5.3) that composes a batch; it never sends the steps one by
  one.
- **D4. A batch can be tested before it is staged or deployed (Dan).** This
  needs backend work, built **before** any front-end work (Dan): the batch
  dry run (§4.1).
- **D5. Authentication: log in with the existing API token, for now (Dan).**
  The API exchanges it for a server-side session held in a cookie (§4.2).
  Username/password and multi-user accounts stay out (arch non-goal).
- **D6. One container, one origin (Claude's call).** `mooring-api` serves
  the built UI from the same address and port as `/v1`. No second container,
  no CORS, nothing installed on ns10 (arch G9 holds).
- **D7. No secret ever reaches the browser beyond what the API returns
  (Claude's call).** The UI shows `[REDACTED]` as the API does, sends the
  TSIG secret only in key create/update forms (write-only field, never
  pre-filled), and never stores the token: it is sent once to log in.

## 3. Approaches considered (front-end stack)

| Approach | Trade-off | Verdict |
| --- | --- | --- |
| Go `html/template` + htmx, served by `mooring-api` | No JS toolchain; but htmx wants HTML from the server and the API returns JSON: every region would need a second, HTML set of handlers next to the JSON ones (G4a makes them all writable), doubling the API surface | rejected |
| **Svelte (SvelteKit, static output) embedded in `mooring-api`** | Consumes `/v1` as is through a client typed from `/v1/openapi.json`; Node only at build time inside the Docker build stage; small bundle, no runtime server; comfortable for the diff view, free grid, expression editing | **chosen (Claude's recommendation, Dan agreed)** |
| React + Vite | Same shape as Svelte, larger ecosystem, more boilerplate and a heavier bundle; nothing here needs what it adds | rejected |

Authentication approaches: (1) log in with the existing API token, session
cookie; (2) username + password with a new credential store. **Dan chose 1,
for now.**

## 4. Backend work (leg 10a, before any front-end code)

### 4.1 Batch dry run (D4)

- `POST /v1/draft/batch?dry_run=true`, same body as a batch, `If-Match`
  required as for a real batch (so the answer is about a known draft).
- Runs exactly the real batch's path (plan, L1, L2, refusal rules, apply to
  a scratch copy of the draft, L3 on the final state, profile checks),
  then renders the result with the render self-check and runs **L4**
  (`dhcpd -t` through the helper, as `POST /v1/draft/validate` does, reusing
  `deploy.Deployer.Validate` on the rendered bytes). **Stores nothing**: no
  revision, no draft change, the response `ETag` is the unchanged draft
  revision. The shared code path is the point: a dry run that passes and a
  real batch with the same body and `If-Match` must give the same results
  (acceptance test).
- **A read-only pipeline entry point** (Claude's call): `draft.Pipeline`
  gets a preview method beside `Apply` that does the same `If-Match` check,
  edit on a scratch copy and L3/profile checks, and returns the would-be
  result without writing. `Apply` and the preview share one internal
  function so they cannot drift; the equivalence test guards it. A dry run
  is **not** refused while a deployment runs: L1–L3 run, L4 is reported as
  not run (below).
- Refusals (4xx problem documents) are identical to the real batch's, so
  the UI handles both the same way.
- Success is `200` with: `dry_run: true`, the per-operation `results`,
  `effects`, `warnings` (as the real batch), `diff` from the **deployed**
  revision to draft+batch, textual and semantic, secret masked (the same
  shape as `GET /v1/draft/diff`), and `test`: `{ "ran": true, "ok": bool,
  "problems": [...] }` (masked), or `{ "ran": false, "reason": "…" }` when
  the helper is unavailable or a deployment is running; L1–L3 results are
  still returned then (Claude's call: a dry run without L4 is still worth
  showing, and it says plainly that L4 did not run).
- Audited as a read-type event (who, when, ok or not), no body (Claude's
  call).
- OpenAPI: documented in `openapi.json`.

### 4.2 Sessions (D5)

All Claude's calls unless marked.

- `POST /v1/session` with `{"token": "…"}`: checks the token as the bearer
  middleware does (`store.TokenCheck`); on success creates a session and
  answers `204` with `Set-Cookie: mooring_session=<random 256-bit>; Path=/;
  Secure; HttpOnly; SameSite=Strict`. The session row stores only a hash of
  the cookie value, the token id it came from, created and last-seen times.
  Failure: `401`, counted in the existing aggregated 401 audit (leg 8c).
- `GET /v1/session`: `200` `{ "authenticated": true, "expires_at": … }` or
  `401`. Lets the UI decide whether to show the login page.
- `DELETE /v1/session`: logout; deletes the row, clears the cookie.
- `expires_at` is the earlier of the idle and the absolute expiry. Every
  authenticated request through the session bumps last-seen, except `GET
  /v1/session` itself (so an idle tab polling it does not stay logged in).
- Audit: writes through a session are audited with the session's token id
  and `via: "session"`; bearer writes as today.
- Lifetime: idle timeout 30 minutes, absolute 12 hours (constants, may become
  configuration later). Deleting or rotating the token deletes its sessions.
- The auth middleware accepts **either** a bearer token **or** a valid
  session cookie on every `/v1` route that needs auth. Bearer behaviour is
  unchanged for `moor`, curl and Postman.
- **CSRF:** SameSite=Strict, plus on every cookie-authenticated request whose
  method is not GET/HEAD the `Origin` header must equal the API's own origin
  (`https://` + the request's `Host` header; there is no proxy in front of
  `mooring-api`, so `Host` is authoritative); missing or different → `403`
  problem `csrf`. Bearer-authenticated requests are exempt.
- Storage: a new ent table and migration in `internal/store`.
- The login page is unauthenticated; so are the static UI files (they hold
  no data or secrets).

### 4.3 Serving the UI (D6)

- The built UI is embedded with `go:embed` (package `internal/webui`) and
  served at `/` (everything outside `/v1/`), with SPA fallback to
  `index.html` for unknown non-`/v1` paths.
- Security headers on UI responses: `Content-Security-Policy: default-src
  'self'; frame-ancestors 'none'` (no inline scripts; adjust only as the
  Svelte build requires, documented), `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: no-referrer`.
- Access: Dan opens `https://ns10.apps.homelab.org:18443/` (a name in the
  certificate's SANs). The self-signed certificate is trusted once on the
  laptop (imported into the OS/browser trust store; steps in
  `deploy/README.md`, written in 10b), so `Secure` cookies and the browser
  work without warnings. Playwright tests use a locally generated cert with
  `ignoreHTTPSErrors` (Claude's call).
- 10a ships a **placeholder** `index.html` so the Go build and gate work
  without Node; 10b replaces it with the real build.

### 4.4 OpenAPI completeness

`openapi.json` is hand-written; the UI's types are generated from it, so a
gap there is a UI bug. 10a adds a test that every registered route appears
in the spec (method + path), and fixes the gaps it finds.

### 4.5 Batch step summaries (Dan, 2026-12-03; built first in 10b)

Every write route already builds a one-line human summary
(`draft.ChangeDesc.Summary`, e.g. "add option space X"). The batch keeps
them: `results[i].summary` in the real batch's and the dry run's answer, and
the stored draft change of a batch carries the step summaries (not "batch
of N operations"), so the draft view and deployment history say what a
batch did. No user-written note (Dan: the backend's summaries are enough).

## 5. Front end

### 5.1 Stack (Claude's calls)

- Svelte 5 + SvelteKit with `adapter-static` (SPA mode, `ssr = false`),
  TypeScript strict, Vite.
- API client: `openapi-typescript` generates types from
  `internal/api/openapi.json`; `openapi-fetch` as the thin typed fetch
  wrapper. Requests use `credentials: "same-origin"`; no token in JS.
- No UI component framework; plain Svelte components and one CSS file of
  design tokens (light and dark). The look is settled with Dan at the start
  of leg 10b with mockups (visual companion), then held.
- Source in `web/` at the repo root; build output copied into
  `internal/webui/dist/` (gitignored except the placeholder) for `go:embed`.
- Node: the current LTS, pinned by version in `web/.nvmrc` and by digest in
  the Docker build stage. `package-lock.json` committed; `npm ci` only.
- Tests: `svelte-check` and `vitest` for components and the API wrapper;
  Playwright end-to-end tests against a local `mooring-api` (with a local
  isc-dhcpd test container for deploy flows, never ns10), as each leg's
  acceptance.
- Gate: `scripts/gate.sh` runs `npm ci` (needs network on the laptop, as
  `go` module downloads already do), `svelte-check`, `vitest` and the
  production build when `web/` changed (like the dhcpd step); Playwright runs
  as leg acceptance, not on every gate (cost).
- Docker: a Node build stage in `deploy/Dockerfile` builds `web/` before
  the Go stage; the image stays static Go on the same base. `deploy/build.sh`
  unchanged in use.

### 5.2 Look and layout (look settled with Dan, 2026-12-03)

**Look (Dan):** direction **A · Console** — dense, GitHub-like palette,
values (MACs, addresses, paths, diffs) in monospace, a left sidebar, the
draft bar on top — in a **light and a dark variant**. The theme follows the
OS setting, with a toggle in the header (Claude's call). Mockups kept for
reference in `mockups/10b-0*.html` (fragments for the brainstorm frame;
example data only):

| Token | Light | Dark |
| --- | --- | --- |
| background | `#ffffff` | `#0f1419` |
| chrome (header, sidebar) | `#f6f8fa`, border `#d0d7de` | `#161b22`, border `#30363d` |
| text / muted | `#1f2328` / `#656d76` | `#c9d1d9` / `#8b949e` |
| primary | `#0969da` | `#1f6feb` |
| deploy / ok | `#1f883d` (ok text `#1a7f37` on `#dafbe1`) | `#238636` |
| draft / warning | `#7d4e00` on `#fff8c5` | `#e3b341` on `#3d2e00` |
| error | `#cf222e` | `#ff7b72` on `#490202` |

**Editing (Dan): full pages.** Every entity opens on its own page with a
breadcrumb (`Reservations › nas-01`): fields, options, statements, blocks,
comments; **Apply to draft**, **Add to batch**, **Delete…** at the bottom;
backend errors under the field their `path` names.

**Batch page (Dan: as mocked):** the sidebar's `Batch (N)` opens it: the
queued steps (reorderable, editable, removable), each with the backend's
step summary (§4.5) and, after a test or a refusal, its result; **Test
batch** shows `dhcpd -t`, warnings, effects and the diff vs deployed;
**Stage batch**; **Clear**.

**Deploy page (Dan: as mocked):** the draft bar's Deploy opens a
confirmation page: masked diff vs deployed, a fresh `POST
/v1/draft/validate` result, warnings, then **Deploy now** → "deploying…"
until the single API answer → result page (applied + backup name, or the
failed step and what the API says it left). No invented step-by-step
progress: the API answers once (D1).

Original layout sketch (Claude's call, still valid):

```
┌────────────────────────────────────────────────────────────────────────┐
│ Mooring  ns10         Draft: 3 changes · 2 warnings  [Diff][Test][Deploy]│
├──────────────┬─────────────────────────────────────────────────────────┤
│ Global       │  Subnets › 192.168.30.0/24                    [Edit]    │
│ Subnets      │  ───────────────────────────────────────────────────    │
│  └ Pools     │  options, statements, pools, blocks, comments…          │
│ Reservations │                                                         │
│ Shared nets  │                                                         │
│ Groups       │                                                         │
│ Classes      │                                                         │
│ Keys · Zones │                                                         │
│ Option defs  │                                                         │
│ Peers        │                                                         │
│ Profile      │                                                         │
│ ──────────── │                                                         │
│ Batch (2)    │                                                         │
│ Deployments  │                                                         │
│ Drift        │                                                         │
└──────────────┴─────────────────────────────────────────────────────────┘
```

- A permanent **draft bar**: change count, warnings, Diff (`GET
  /v1/draft/diff`), Test (`POST /v1/draft/validate`), Discard (`DELETE
  /v1/draft`, confirmed), Deploy (shows the diff, asks for confirmation,
  `POST /v1/deployments`).
- "ns10" in the header is only the instance's label (one API per DHCP
  server, arch non-goal); there is no server switcher.
- Reads show the draft view by default, with a toggle for `?view=deployed`.

### 5.3 Editing and the operation builder

- Every edit form offers **Apply to draft** (the single region request) and
  **Add to batch** (D3).
- The **batch** panel lists the queued operations (method, path, a summary
  of the body), lets the user reorder and remove them, and offers **Test
  batch** (dry run, §4.1: results, effects, warnings, diff, `dhcpd -t`
  outcome) and **Stage batch** (the real batch). Errors are shown against
  the operation their `operations[i]` path names.
- Every region write the UI offers is batchable: the batch accepts every
  region path (global, reservations, subnets and pools, shared networks,
  groups, classes and subclasses, failover peers, option spaces and
  definitions, keys, zones, comments, blocks, profile; `opSegments` in
  `internal/api/batch.go`). Draft and deployment actions (diff, validate,
  discard, deploy, restore, reconcile) are single calls by nature, never
  batch steps.
- Reordering, or addressing an entity an earlier step renames or creates,
  is the user's composition; the backend decides (`set_twice`,
  `undoes_earlier`, `targets_deleted`, `not_found`) and the UI shows its
  answer on the step. The UI never rewrites paths of later steps (D1).
- The queued batch is kept in `localStorage` until it is staged or cleared,
  so a reload does not lose it (Claude's call; client state, not logic). No
  TTL: a stale batch is refused or answered by the backend like any other.
- A `401` mid-edit (session expired) shows the login form over the page and
  keeps form and batch contents; after login the user resubmits.
- Conflicts: the UI keeps the last `ETag` and sends `If-Match`; a `412`
  shows "the draft changed elsewhere", reloads, and keeps the user's batch
  or form contents for a retry the user starts. No automatic retry or merge
  (D1).
- Problem documents (`errors[]` with `path`/`code`/`message`, L3
  `check`/`subject`/`message`) are shown next to the field their `path`
  names, or at the top of the form when there is none.

### 5.4 Expressions

Expression fields take the **text** form (`{"text": "…"}`) in a plain text
input; the API parses it and returns both `expr` and `expr_text`. A
graphical tree editor is not in scope (Claude's call: the text form is
complete and the API does the parsing, per D1).

## 6. Legs (Claude's call; Dan approves each before the next starts)

The front end is "leg 10" (the client leg); the `moor` CLI, formerly leg 10,
becomes a later leg on the same API (B-059). Front-end legs come **before
leg 9b** because Dan wants the UI up as soon as possible; the free-address
grid screen follows 9b.

| Leg | Builds | Accepted when |
| --- | --- | --- |
| 10a | §4: batch dry run, sessions + CSRF, UI serving with placeholder, OpenAPI completeness test | API tests: dry run == real batch on the same input, stores nothing, L4 ran/not-ran cases, masked secrets; session login/logout/expiry/token-deletion; CSRF refusals; bearer unchanged; gate green |
| 10b | batch step summaries (§4.5); `web/` scaffold, build in gate and Dockerfile, look settled with Dan, login/logout, layout, draft bar (diff, test, discard, deploy), deployments + restore, drift + reconcile, global parameters and options | Playwright: log in, change a global option, see the diff, test, deploy against a local API + local isc-dhcpd container |
| 10c | Reservations, subnets, pools, keys (write-only secret), zones, option spaces and definitions, comments; the operation builder with Test/Stage batch | Playwright: a two-step batch (subnet + pool) tested then staged; a refused batch shows the error on the right step |
| 10d | Shared networks, groups, classes/subclasses, failover peers, conditional/event blocks (text expressions), site profile (ranges), revisions, export | Playwright: one create/edit/delete per region; D2 parity checklist against `openapi.json` complete |

After 9b: the free grid and reservation-pairs screens. Deploying any of
this to ns10 follows `mooring-deploy`, behind Dan's go.

## 7. Constraints carried over

- Every subagent on sonnet (`model: sonnet`); briefs per `mooring-brief`.
- Topic branch per leg; merge only on Dan's explicit word.
- No secrets in git, issues, PRs or output: the UI's tests use generated
  tokens and a test TSIG secret, never ns10's.
- Never touches ns10 without Dan's go.

## 8. Left to the builder

- Exact component structure, routing paths, CSS tokens (after the 10b look
  is settled).
- Exact JSON field names of the dry-run response beyond §4.1, and of the
  session endpoints.
- The session table's ent schema and migration number.
- How `gate.sh` detects `web/` changes (same pattern as the dhcpd step).

## 9. Amendments to the architecture (with this document's approval)

- §1 Non-goals: "A web UI" is removed; a web front end is in scope per this
  document.
- §4 diagram/table: `mooring-api` also serves the web UI (§4.3 here).
- §8.1: auth is a bearer token **or** a session cookie (§4.2 here).
- §10 and §13: leg 10 is the web front end (10a–10d); `moor` moves to a
  later leg.
