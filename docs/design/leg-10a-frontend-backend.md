# Leg 10a: backend for the web front end

Status: planned 2026-12-03. Branch `leg/10a-frontend-backend`, stacked on
`design/frontend` (the approved front-end design, not yet merged).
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
  `TestOpenAPIMatchesRoutes` (`internal/api/openapi_test.go:15`); 10a only
  keeps it green for the new routes.

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 10a-1 | `draft.Pipeline.Preview` shares one internal function with `Apply` (everything up to the commit); `Apply` = that + commit | the dry run must not drift from the real batch | a refactor of `Apply` with full draft tests as the guard |
| 10a-2 | Preview takes `p.mu` but does not refuse while a deployment runs; the API then reports `test.ran: false, reason: "deployment_running"` | design §4.1 | none |
| 10a-3 | A `NoChange` dry run (batch equals the draft) still answers 200 with `changed: false` and runs L4 | it is still a test of the would-be file | none |
| 10a-4 | Sessions: cookie value 32 random bytes base64url; table stores SHA-256 only; constants `SessionIdle = 30*time.Minute`, `SessionMax = 12*time.Hour` in `internal/store` | design §4.2 | none |
| 10a-5 | `TokenDelete` deletes the token's sessions in the same transaction | "rotating the token ends its sessions" | none |
| 10a-6 | Audit rows gain `via` (`"bearer"` or `"session"`, empty for unauthenticated/aggregate); one migration 0007 adds it with the sessions table | design §4.2 audit | a column nobody reads |
| 10a-7 | Origin check also applies to `POST /v1/session` (login CSRF); expected origin is `"https://"+r.Host`, or `"http://"+r.Host` when `r.TLS == nil` (tests) | no proxy in front | none |
| 10a-8 | A failed login is counted in the aggregated 401 audit (auditNote flag), not audited per request | leg 8c audit flood rule | none |
| 10a-9 | Static UI requests (non-`/v1/` GET/HEAD) are public, not audited and not logged per request | noise; they hold no data | none |
| 10a-10 | Non-`/v1/` requests other than GET/HEAD answer the 405 problem with `Allow: GET, HEAD` | consistent with `route` | none |
| 10a-11 | `internal/webui/dist/` is gitignored except `dist/index.html` (placeholder); `go:embed all:dist` | Go build works without Node | 10b must copy its build there |

## 3. Acceptance

- A dry run and a real batch with the same body and `If-Match` give the
  same results, effects and warnings; the dry run leaves the draft head,
  `ETag` and change list unchanged.
- Dry run L4 cases: ran ok, ran with problems (masked), not run (no helper;
  deployment running).
- No secret in any dry-run body (diff, problems).
- Session login, `GET`, logout, idle and absolute expiry, deletion with the
  token; cookie flags; CSRF refusals; bearer unchanged.
- `GET /` and an unknown UI path serve the placeholder with the security
  headers and no auth; `/v1/...` unknown paths still answer problem 404.
- `scripts/gate.sh` green.

## 4. Progress

(Filled in during the leg.)

## 5. Results

(Filled in at the checkpoint.)
