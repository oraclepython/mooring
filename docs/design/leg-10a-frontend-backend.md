# Leg 10a: backend for the web front end

Status: **built 2026-12-03**, awaiting Dan's review and merge go. Branch
`leg/10a-frontend-backend`, stacked on `design/frontend` (the approved
front-end design, not yet merged). Base 785469c, head: see §5.
Spec: [`2026-12-03-frontend-design.md`](2026-12-03-frontend-design.md) §4.
Plan: [`../plans/leg-10a-frontend-backend.md`](../plans/leg-10a-frontend-backend.md).

## 1. Scope

Backend only, no front-end code (Dan: the batch test comes before any
front-end work):

- Batch dry run: `POST /v1/draft/batch?dry_run=true` (design §4.1).
- Sessions: `POST/GET/DELETE /v1/session`, cookie auth beside bearer, CSRF
  Origin check, sessions die with their token (design §4.2).
- Serving the embedded UI at `/` with a placeholder page (design §4.3).
- OpenAPI completeness (design §4.4): already guarded by
  `TestOpenAPIMatchesRoutes` (`internal/api/openapi_test.go:15`); 10a kept
  it green for the new routes.

## 2. Decisions

Dan (2026-12-03, design session): dry run before any front-end code; login
with the existing token; no idempotency key on batches (`If-Match` already
makes a resent batch a 412, never a double apply). Claude's calls: §7.

## 3. Endpoints

| Route | Auth | Answer |
| --- | --- | --- |
| `POST /v1/draft/batch?dry_run=true` | bearer or session | 200 `{dry_run, etag (unchanged), changed, results, effects, warnings, pre_existing, diff {text, semantic}, test}`; `test` = `{ran: true, ok, problems}` or `{ran: false, reason: no_helper | deployment_running | files_failed | helper_failed}`; refusals identical to the real batch; `dry_run` other than true/false → 400 `invalid_value` |
| `POST /v1/session` | public; Origin must match | `{"token": …}` → 204 + `Set-Cookie: mooring_session=…; Path=/; Secure; HttpOnly; SameSite=Strict`; wrong token 401, bad Origin 403 `csrf`, missing token 400 `required` (all counted in the unauthenticated aggregate) |
| `GET /v1/session` | bearer or session (does not bump idle) | 200 `{authenticated, via: bearer|session, expires_at}` |
| `DELETE /v1/session` | bearer or session | 204 + clearing cookie; ends the session only when the request authenticated by it |
| any non-`/v1` path | public, not audited | GET/HEAD: embedded UI with SPA fallback and CSP/nosniff/no-referrer headers; other methods 405 `Allow: GET, HEAD` |

Cookie-authenticated writes need `Origin` = `https://<Host>` (`http://` when
not TLS, tests only) else 403 `csrf`. A Bearer header, when present with a
token, decides alone. Audit rows carry `via`.

## 4. Progress

Done; see §5. Ledger (scratch): `.superpowers/sdd/leg-10a-frontend-backend/`.

## 5. Results (built 2026-12-03)

| Task | Commits | Built |
| --- | --- | --- |
| 1 | 785469c..bdabeb3 | `draft.Pipeline.Preview` / `PreviewResult`; `Apply` and `Preview` share `Pipeline.check` |
| 2 | bdabeb3..5a22ccd | batch dry run (`dryRunBatch`, `dryRunTest`), `diffView` shared with `GET /v1/draft/diff`, OpenAPI `BatchDryRun` |
| 3 | 5a22ccd..25b7965 | `Session` ent schema, migration `0007_sessions.sql` (sessions table; `audit_log` rebuilt with `via`), `Session*` store methods, `TokenDelete` cascades in one transaction |
| 4 | 25b7965..d8fa6a9 | `internal/api/session.go`, bearer-or-cookie `authenticate`, CSRF check, login audit through the audit note, OpenAPI `cookieAuth` |
| 5 | d8fa6a9..b3534e7 | `internal/webui` (embedded `dist/`, placeholder `index.html`, SPA fallback, security headers), UI branch first in `ServeHTTP` |
| fix wave | b3534e7..fa5fb72 | whole-branch review minors: logout scoped to the session that authenticated; `files_failed` reason |

Whole-branch review (sonnet): ready to merge, Critical 0, Important 0,
Minor 4 (two fixed, two to the backlog: B-077, B-078). Nothing skipped.
Acceptance (§3 of the plan) met by tests; gate green.

## 6. Notes for later legs

- **Deploying 10a to ns10** needs migration 0007: take the data backup first
  (README §10/§11, as for 9a); a binary rollback after 0007 needs that
  backup. Behind Dan's go.
- **10b** copies its Svelte build into `internal/webui/dist/` (gitignored
  except the placeholder `index.html`) before `go build`; the CSP is
  `default-src 'self'; frame-ancestors 'none'` — the build must not need
  inline scripts or styles, or the CSP change is documented.
- The UI logs in with `POST /v1/session` and must send `Origin` (browsers
  do) on every write; `GET /v1/session` is safe to poll (no idle bump).
- If a TLS-terminating proxy is ever put in front of `mooring-api`, the
  Origin rule needs a configured public origin (today derived from
  `r.TLS`/`r.Host`; fails closed with 403).
- The `files_failed` dry-run test skips when tests run as root.

## 7. Decision log

1. Plan, 2026-12-03, Claude's call: `Pipeline.Preview` shares one internal
   function with `Apply` (everything before the commit), so the dry run
   cannot drift from the real batch.
2. Plan, 2026-12-03, Claude's call: a dry run is not refused while a
   deployment runs; L1–L3 run and `test.reason` is `deployment_running`.
3. Plan, 2026-12-03, Claude's call: a no-change dry run still answers 200
   (`changed: false`) and runs `dhcpd -t`.
4. Plan, 2026-12-03, Claude's call: cookie value 32 random bytes
   base64url, only SHA-256 stored; `SessionIdle` 30 min, `SessionMax` 12 h
   in `internal/store`; session id hex of 16 random bytes.
5. Plan, 2026-12-03, Claude's call: `TokenDelete` deletes the token's
   sessions in the same transaction; `SessionCheck` also refuses a session
   whose token is gone.
6. Plan, 2026-12-03, Claude's call: audit rows gain `via`; one migration
   (0007) adds it with the sessions table.
7. Plan, 2026-12-03, Claude's call: the Origin check also covers `POST
   /v1/session` (login CSRF); expected origin from `r.TLS` and `r.Host`
   (no proxy in front of `mooring-api`, which terminates TLS itself).
8. Build, 2026-12-03, Claude's call: every login refusal (400/401/403/413)
   goes to the unauthenticated aggregate, not per-request audit rows: the
   route is open, so per-request rows would let anyone grow the table.
9. Plan, 2026-12-03, Claude's call: static UI requests are public, not
   audited and not logged per request; non-GET/HEAD outside `/v1` is a 405.
10. Plan, 2026-12-03, Claude's call: `internal/webui/dist/` gitignored
    except the placeholder `index.html`; `go:embed all:dist`.
11. Build, 2026-12-03, Claude's call: the draft result type is
    `draft.PreviewResult` (not `Preview`, which is the method).
12. Build, 2026-12-03, Claude's call: an `Authorization` header that is not
    `Bearer <token>` falls through to the cookie.
13. Review, 2026-12-03, Claude's call: `DELETE /v1/session` ends only the
    session that authenticated the request; dhcpd -t test-file write
    failures are `files_failed`, not `helper_failed`.
14. Review, 2026-12-03, Claude's call: two review minors parked in the
    backlog (B-077 unpruned expired sessions; B-078 dry-run polish:
    Deploying check after Preview, unbounded concurrent dry runs,
    audit_log id sequence reset by 0007).
