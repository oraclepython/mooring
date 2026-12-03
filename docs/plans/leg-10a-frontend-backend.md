# Leg 10a: backend for the web front end — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task (Dan, 2026-12-03: sonnet subagents, controller verifies). Each task is dispatched from a brief in `.superpowers/sdd/leg-10a/task-N-brief.md` (skill `mooring-brief`), which adds line anchors; this plan fixes the decisions.

**Goal:** a batch dry run (L1–L4, stores nothing), cookie sessions beside the bearer token, and the embedded UI served at `/`, so the front-end legs can start.

**Architecture:** `draft.Pipeline` gets `Preview`, sharing its body with `Apply` minus the commit; the batch handler answers `?dry_run=true` from it plus a diff and `deploy.Deployer.Validate`. Sessions are a new ent table; `Server.ServeHTTP` accepts bearer or cookie and checks `Origin` on cookie writes. A new `internal/webui` package embeds `dist/` and `Server` serves it for non-`/v1/` paths.

**Tech Stack:** Go (current stable), `net/http`, ent + modernc SQLite, Atlas migrations via `go generate ./internal/store`.

**Spec:** `docs/design/2026-12-03-frontend-design.md` §4 (approved by Dan 2026-12-03); rulings in `docs/design/leg-10a-frontend-backend.md` §2.

## Global Constraints

- Business logic in the backend only (design D1); nothing here is UI-specific except serving files.
- Bearer-token behaviour is unchanged for every existing route and test.
- No secret (TSIG, token, cookie value) in any response body, log line, audit row or error message; the session table stores only SHA-256 of the cookie value.
- Cookie: `mooring_session=<value>; Path=/; Secure; HttpOnly; SameSite=Strict`; idle 30 min, absolute 12 h.
- Every new route is in `internal/api/openapi.json` (`TestOpenAPIMatchesRoutes` stays green).
- Every subagent on sonnet; never read `template/`; never touch ns10; commit locally only, explicit paths.
- Gate: `scripts/gate.sh` prints `gate: green` after every task. Commit trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A dry run while the draft changed elsewhere: stale `If-Match` → 412, exactly as the real batch (Task 2).
2. A dry run that touches a key's secret: the diff and `dhcpd -t` problems show `[REDACTED]`, never the secret (Task 2).
3. A session whose token was deleted (rotation) is refused at once, not at expiry (Tasks 3, 4).
4. A cookie-authenticated write with no `Origin` header (some clients omit it) is refused 403, while the same write with a bearer token and no `Origin` succeeds (Task 4).
5. A path like `/v1` (no slash), `/v1/`, or `/v1/unknown` is never answered with the UI page (Task 5).

Each has a test in the owning task.

---

### Task 1: `draft.Pipeline.Preview`

**Files:**
- Modify: `internal/draft/draft.go` (`Apply` at :158, `Result` at :88)
- Test: `internal/draft/draft_test.go`

**Interfaces — Produces:**
- `type Preview struct { Result; Head *model.Model }` — `Result` as `Apply` would return it (`Draft` and `ETag` are the **unchanged** draft's; `NoChange` set when the result equals the head); `Head` the would-be head model (unmasked; callers mask).
- `func (p *Pipeline) Preview(ctx context.Context, ifMatch string, desc ChangeDesc, edit func(*model.Model) error) (Preview, error)` — same refusals as `Apply` (`ErrNoPrecondition`, `ErrPrecondition`, `*Refusal`), but never `ErrDeploymentRunning`, never calls `Store.Commit`, never adds to `p.snaps`.
- Ruling 10a-1: move `Apply`'s body up to (not including) the R16 no-change return and `Store.Commit` into one unexported function both call; `Apply`'s behaviour is unchanged.

- [ ] **Step 1: Failing tests**
  - `TestPreviewMatchesApply`: same draft, same edit (add a host) → `Preview` then `Apply` with the same `ifMatch`: equal `Effects`, `Warnings`, `PreExisting`; `Preview.Head` semantically equals the applied head (`equiv.Diff` empty).
  - `TestPreviewStoresNothing`: after `Preview`, `Store.Draft` has the same `HeadID` and `len(Changes)`; the store's revision count is unchanged.
  - `TestPreviewRefusals`: empty `ifMatch` → `ErrNoPrecondition`; stale → `ErrPrecondition`; an edit making a duplicate MAC → `*Refusal` 422 with the same findings `Apply` gives.
  - `TestPreviewWhileDeploying`: with `p.deploying` set, `Apply` → `ErrDeploymentRunning`, `Preview` succeeds.
  - `TestPreviewNoChange`: an edit that changes nothing → `NoChange == true`, `Head` non-nil.
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/draft/ -run Preview`
- [ ] **Step 3: Implement** the shared function and `Preview`.
- [ ] **Step 4: Gate green** (all existing draft tests unchanged).
- [ ] **Step 5: Commit** `draft: Preview, the batch dry run's read-only Apply (leg 10a)`

### Task 2: `POST /v1/draft/batch?dry_run=true`

**Files:**
- Modify: `internal/api/batch.go` (`handleBatch` at :79), `internal/api/openapi.json`
- Test: `internal/api/batch_dryrun_test.go` (new)

**Interfaces — Consumes:** `Pipeline.Preview` (Task 1); `draft.TextDiff` and the semantic-diff code `handleDraftDiff` uses (`internal/api/views.go:230`) — extract the masked base→head diff into `func (s *Server) diffView(ctx context.Context, base, head *model.Model) (map[string]any, error)` and use it in both; `render.SelfCheck`; `s.deployer()` and `d.Validate` as `handleValidate` does (`internal/api/deployments.go:350`), `maskLines`.

**Behaviour:**
- `dry_run` query: absent or `false` → real batch (unchanged); `true` → dry run; any other value → 400, `errors[0] = {path: "dry_run", code: "invalid_value", message: "dry_run is true or false"}`.
- Same `If-Match`, decoding, `planBatch`, `composeBatch` as the real batch; `Preview` instead of `Apply`. Refusals: identical problem documents.
- 200 body: `{"dry_run": true, "etag": <unchanged draft ETag>, "changed": !NoChange, "results": [...], "effects": [...], "warnings": [...], "pre_existing": [...], "diff": <diffView(base=draft base, head=Preview.Head)>, "test": T}`; header `ETag` = the unchanged draft ETag.
- `T`: `{"ran": true, "ok": true, "problems": []}` / `{"ran": true, "ok": false, "problems": [masked]}`; `{"ran": false, "reason": R}` with `R` = `"no_helper"` (deployer unavailable: no live file or no helper), `"deployment_running"` (`s.pipeline.Deploying()`), or `"helper_failed"` (a `*deploy.Error` other than `ErrTestFailed`).

- [ ] **Step 1: Failing tests** (helper fake as in `deployments_test.go`)
  - `TestDryRunEqualsBatch`: body = add subnet + add pool; dry run → 200, `dry_run: true`; then the real batch with the same body and `If-Match` → same `results`, `effects`, `warnings`.
  - `TestDryRunStoresNothing`: after a dry run, `GET /v1/draft` has the same `ETag` and changes; response `ETag` header equals it.
  - `TestDryRunRefusalSameAsBatch`: a batch with a bad MAC in op 1 → same status and `errors` (`path` `operations[1].…`) from both.
  - `TestDryRunStale`: stale `If-Match` → 412 (Review Focus 1).
  - `TestDryRunTest`: helper ok → `test.ran && test.ok`; helper reports a problem → `ok: false`, problems listed; no helper → `ran: false, reason: "no_helper"`; deploying → `"deployment_running"`.
  - `TestDryRunMasksSecret`: a batch creating a key with a secret → the response body does not contain the secret; `diff` shows `[REDACTED]` (Review Focus 2).
  - `TestDryRunBadParam`: `?dry_run=yes` → 400 `invalid_value`.
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/api/ -run DryRun`
- [ ] **Step 3: Implement**; document the query parameter, the 200 schema and the `test` object in `openapi.json`.
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `api: batch dry run with dhcpd -t (leg 10a)`

### Task 3: Store — sessions and audit `via`

**Files:**
- Create: `internal/store/ent/schema/session.go`; migration `internal/store/migrations/0007_sessions.sql` (generated: `go generate ./internal/store/ent && go generate ./internal/store`)
- Modify: `internal/store/ent/schema/auditlog.go` (field `via`, string, default `""`), `internal/store/store.go` (interface, `AuditEntry.Via`, constants), `internal/store/sqlite.go` (`TokenDelete` at :391, new methods)
- Test: `internal/store/store_test.go`

**Interfaces — Produces:**
- `const SessionIdle = 30 * time.Minute`, `const SessionMax = 12 * time.Hour`
- Schema `Session`: `hash` bytes unique immutable (SHA-256 of the cookie value), `token_id` string indexed, `created_at` time immutable, `last_seen` time.
- `SessionCreate(ctx, tokenID string, now time.Time) (plaintext string, err error)` — 32 random bytes, base64url without padding.
- `SessionCheck(ctx, plaintext string, now time.Time, touch bool) (tokenID string, expires time.Time, ok bool, err error)` — ok when the row exists, its token still exists, `now < last_seen+SessionIdle` and `now < created_at+SessionMax`; an expired row is deleted and `ok == false`; `touch` sets `last_seen = now`; `expires` = the earlier of the two limits (after touch).
- `SessionDelete(ctx, plaintext string) error` — no error when absent.
- `TokenDelete` deletes the token's sessions in the same transaction (ruling 10a-5).
- `AuditEntry.Via string` stored in `via`.

- [ ] **Step 1: Failing tests**
  - `TestSessionLifecycle`: create → check ok (tokenID matches, `expires = now+30m`); delete → check not ok.
  - `TestSessionIdle`: check at `now+29m` with touch ok; then at `now+29m+29m` ok; at last touch `+31m` not ok and the row is gone.
  - `TestSessionAbsolute`: touching every 20 min, check at `created+12h+1s` not ok.
  - `TestSessionNoTouch`: check with `touch=false` at `+20m`, then at `+31m` not ok.
  - `TestSessionDiesWithToken`: `TokenDelete(id)` → `SessionCheck` not ok at once (Review Focus 3).
  - `TestSessionHashOnly`: the stored `hash` ≠ plaintext and equals `sha256(plaintext)`.
  - `TestAuditVia`: an entry with `Via: "session"` reads back with it.
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/store/ -run 'Session|AuditVia'`
- [ ] **Step 3: Implement**; regenerate ent and the migration; `atlas.sum` updated by the generator.
- [ ] **Step 4: Gate green** (migration test included).
- [ ] **Step 5: Commit** `store: sessions and audit via (leg 10a)`

### Task 4: API — session endpoints, cookie auth, CSRF

**Files:**
- Create: `internal/api/session.go`
- Modify: `internal/api/server.go` (`ServeHTTP` at :278, `NewServer` at :219), `internal/api/auth.go`, `internal/api/audit.go` (`auditNote` at :18, `audit` at :34), `internal/api/openapi.json`
- Test: `internal/api/session_test.go` (new)

**Interfaces — Consumes:** Task 3's store methods and constants.
**Produces:** `const sessionCookie = "mooring_session"`; `func (s *Server) RegisterSession()` (called where the other `Register…` are, including `TestOpenAPIMatchesRoutes`); `auditNote.unauth bool`.

**Behaviour:**
- `POST /v1/session` is public (no auth). Body `{"token": "…"}` (strict decode; missing/empty → 400 `required` at `token`). Origin check first (ruling 10a-7). Valid token → `SessionCreate`, 204, `Set-Cookie` with the exact attributes in Global Constraints (`MaxAge` unset: a browser-session cookie). Invalid → 401 problem, `auditNote.unauth = true` so `ServeHTTP` counts it in the aggregate (ruling 10a-8).
- Authentication order in `ServeHTTP`: `Authorization: Bearer` if present (unchanged; a present-but-wrong bearer is 401 even with a valid cookie); else the `mooring_session` cookie via `SessionCheck(touch = !(GET /v1/session))`; else 401.
- CSRF: cookie-authenticated, method not GET/HEAD → `Origin` must equal the expected origin (ruling 10a-7); missing or different → 403 problem, `errors[0] = {code: "csrf", message: "cross-origin or missing Origin on a cookie-authenticated write"}`.
- `GET /v1/session` → 200 `{"authenticated": true, "via": "session"|"bearer", "expires_at": RFC3339 or null for bearer}`; unauthenticated → the usual 401.
- `DELETE /v1/session` → `SessionDelete` of the request's cookie (if any), 204, `Set-Cookie: mooring_session=; Path=/; Max-Age=0; Secure; HttpOnly; SameSite=Strict`. Authenticated by either means.
- Audit rows: `Via` = `"bearer"` or `"session"`.

- [ ] **Step 1: Failing tests**
  - `TestSessionLogin`: good token + matching Origin → 204; cookie flags exactly `Path=/`, `Secure`, `HttpOnly`, `SameSite=Strict`; the cookie then authenticates `GET /v1/global` (200).
  - `TestSessionLoginBad`: wrong token → 401, no `Set-Cookie`, no per-request audit row, aggregate count +1; foreign Origin → 403 `csrf`; `{}` → 400 `required`.
  - `TestSessionCSRF`: cookie + `PATCH /v1/global` with no Origin → 403 `csrf`; foreign Origin → 403; matching → 200. Bearer + no Origin → 200 (Review Focus 4).
  - `TestSessionGet`: cookie → `via: "session"`, `expires_at` set; bearer → `via: "bearer"`, `expires_at: null`; `GET /v1/session` does not bump last-seen (store fake records `touch`).
  - `TestSessionLogout`: DELETE → 204, clearing cookie; the old cookie → 401.
  - `TestSessionBearerWins`: wrong bearer + valid cookie → 401.
  - `TestSessionTokenRotated`: login, `TokenDelete` → cookie request 401.
  - `TestAuditViaRows`: one bearer request, one cookie request → audit rows with `Via` `"bearer"`, `"session"`.
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/api/ -run 'Session|AuditVia'`
- [ ] **Step 3: Implement**; document the three routes, cookie, 403 `csrf` in `openapi.json` (cookie auth as a second security scheme).
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `api: session login, cookie auth and CSRF check (leg 10a)`

### Task 5: Serve the embedded UI

**Files:**
- Create: `internal/webui/webui.go`, `internal/webui/dist/index.html` (placeholder), `internal/webui/webui_test.go`
- Modify: `internal/api/server.go` (`ServeHTTP`, `NewServer`), `.gitignore` (add `/internal/webui/dist/*` and `!/internal/webui/dist/index.html`)
- Test: `internal/api/webui_test.go` (new)

**Interfaces — Produces:**
- `package webui`: `//go:embed all:dist`; `func Handler() http.Handler` — serves files from `dist/`; a path with no matching file serves `dist/index.html` (SPA fallback, 200); sets on every response `Content-Security-Policy: default-src 'self'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`; `index.html` with `Cache-Control: no-cache`.
- Placeholder `index.html`: a minimal valid HTML page, title "Mooring", body text "The Mooring web UI is not built into this image." No inline script or style.

**Behaviour in `ServeHTTP`:** a path that is not `/v1` and does not start with `/v1/` goes to `webui.Handler()` before auth: GET/HEAD served public, not audited, not logged (ruling 10a-9); other methods → 405 problem with `Allow: GET, HEAD` (ruling 10a-10). `/v1`, `/v1/` and every `/v1/…` path keep today's handling.

- [ ] **Step 1: Failing tests**
  - `TestWebUIIndex` (webui): `GET /` → 200, `text/html`, the three headers, body contains "not built".
  - `TestWebUIFallback`: `GET /reservations/foo` → index.html, 200.
  - `TestWebUIAsset`: with a test `fs.FS` holding `assets/app.js` (make `Handler` wrap an unexported `handler(fs.FS)` so tests can inject) → `application/javascript` or `text/javascript`, the file body.
  - `TestServerWebUIPublic` (api): `GET /` without auth → 200 and no audit row; `POST /` → 405 problem with `Allow: GET, HEAD`.
  - `TestServerV1NotUI`: `GET /v1`, `/v1/`, `/v1/unknown` without auth → 401; with auth → problem 404 (not HTML) (Review Focus 5).
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/webui/ ./internal/api/ -run 'WebUI|V1NotUI'`
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Gate green**; `CGO_ENABLED=0 go build ./cmd/mooring-api` works from a clean checkout (the placeholder is committed).
- [ ] **Step 5: Commit** `api: serve the embedded web UI at / (leg 10a)`

---

Close-out (controller, not a task): whole-branch sonnet review of the security-sensitive diff (Tasks 3–5), then `mooring-checkpoint`. Deploying 10a to ns10 is a separate step behind Dan's go.
