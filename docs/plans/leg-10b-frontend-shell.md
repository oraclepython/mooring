# Leg 10b: front-end shell, draft and deploy flow, global settings — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task (Dan: sonnet subagents, controller verifies). Each task is dispatched from a brief in `.superpowers/sdd/leg-10b-frontend-shell/task-N-brief.md` (skill `mooring-brief`), which adds line anchors; this plan fixes the decisions.

**Goal:** a usable web UI shell in the approved look — login, draft bar, diff/test/deploy, deployments and restore, drift and reconcile, global settings — built into the `mooring-api` image and proven end to end against a local isc-dhcpd.

**Architecture:** SvelteKit SPA in `web/` (static adapter, `ssr = false`), typed from `internal/api/openapi.json`, built into `internal/webui/dist/` and embedded by Go. All logic stays in the API (design D1): pages call `/v1` and show its answers.

**Tech Stack:** Svelte 5, SvelteKit + `@sveltejs/adapter-static`, TypeScript strict, Vite, `openapi-typescript` + `openapi-fetch`, vitest + `@testing-library/svelte`, Playwright; Node 24 LTS; Go (backend, embed, e2e).

**Spec:** `docs/design/2026-12-03-frontend-design.md` (§2 directives, §4.5, §5, §6); rulings in `docs/design/leg-10b-frontend-shell.md` §2. Mockups: `docs/design/mockups/10b-0*.html`.

## Global Constraints

- D1: no business logic in `web/`: no validation beyond input types, no merging, ordering, retrying, diffing or effect computation. Every displayed result comes from an API answer.
- D7: the token is sent only in the `POST /v1/session` body and never stored (no localStorage, no sessionStorage, no JS variable after the request); the TSIG secret field is write-only and never pre-filled; `[REDACTED]` shown as the API returns it.
- Look (design §5.2): A · Console; the token table there is the only source of colours; values (MACs, addresses, paths, diffs) in monospace; light and dark via `prefers-color-scheme` plus a header toggle stored in `localStorage` key `mooring-theme` (`light` | `dark` | absent = follow OS).
- Every request: `credentials: "same-origin"`; writes send `If-Match` with the last `ETag` the page holds; a `412` shows "The draft changed elsewhere — reload" and keeps the form contents; a `401` shows the login overlay and keeps page state; problem documents are shown under the field their `path` names, else at the top of the form.
- No inline `<script>` or `<style>` in authored code; CSP per ruling 10b-3.
- Sonnet subagents only; never read `template/`; never touch ns10; commit locally, explicit paths; never commit `node_modules/`, `web/build/`, `internal/webui/dist/*` (except `.gitkeep`), or test output.
- Gate: `scripts/gate.sh` prints `gate: green` after every task. Commit trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A session that expires while a form is half filled: the overlay appears, the form keeps its values, and after login the user can resubmit (Task 3).
2. Deploy pressed twice quickly, or the page reloaded mid-deploy: only one `POST /v1/deployments` is sent from one click; the button is disabled while the request is pending (Task 4).
3. A deploy that fails at `dhcpd -t` or restart: the result page shows the API's step and message, not "applied" (Task 4).
4. A dark-mode user: every page readable (no hard-coded light colours outside the token file) (Tasks 3–5).
5. A global option whose value the API refuses: the error appears under that option, nothing else on the page changes (Task 5).

Each has a test in the owning task.

---

### Task 1: Batch step summaries (backend)

**Files:** Modify `internal/api/batch.go` (`plannedOp`, `composeBatch`, `handleBatch`, `dryRunBatch`), `internal/api/openapi.json`. Test: `internal/api/batch_test.go` or a new `batch_summary_test.go`.

**Interfaces — Produces:** each element of `results` in the real batch and the dry run is `{"index": i, "status": s, "summary": "<the route's ChangeDesc.Summary>"}`; the batch's stored `draft.ChangeDesc.Summary` is the step summaries joined with `"; "` (ruling 10b-4).

- [ ] **Step 1: Failing tests**
  - `TestBatchResultSummaries`: batch = add host `h1`, patch global → `results[0].summary` equals the summary a single `POST /v1/reservations` for `h1` stores (read it from `GET /v1/draft` after a single write in a separate fixture), `results[1].summary` likewise for the global patch.
  - `TestBatchStoredSummary`: after that batch, the last change in `GET /v1/draft` has `summary == results[0].summary + "; " + results[1].summary`.
  - `TestDryRunSummaries`: the dry run's `results` carry the same summaries.
- [ ] **Step 2: Run, watch them fail.** `go test ./internal/api/ -run 'Summar'`
- [ ] **Step 3: Implement**: keep each op's `desc.Summary` in `plannedOp`; `composeBatch` joins them; results include them; OpenAPI `results` items gain `summary`.
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `api: batch step summaries (leg 10b)`

### Task 2: `web/` scaffold, build pipeline, embed and CSP

**Files:**
- Create: `web/` (SvelteKit project: `package.json` with scripts `dev`, `build`, `check` (svelte-check), `test` (vitest run), `gen:api` (openapi-typescript `../internal/api/openapi.json` → `src/lib/api/schema.d.ts`), `e2e` (playwright test); `package-lock.json`; `.nvmrc` = `24`; `svelte.config.js` with adapter-static `{pages: 'build', assets: 'build', fallback: 'index.html'}`; `src/routes/+layout.ts` with `export const ssr = false; export const prerender = false;`; `vite.config.ts` with the dev proxy of ruling 10b-6; `tsconfig.json` strict; `src/lib/api/client.ts`; `src/routes/+page.svelte` placeholder "Mooring" page; `README.md` (dev workflow, how to point at a local API)).
- Modify: `internal/webui/webui.go` (rulings 10b-2, 10b-3), move `internal/webui/dist/index.html` → `internal/webui/placeholder.html`, add `internal/webui/dist/.gitkeep`; `.gitignore` (`/internal/webui/dist/*`, `!/internal/webui/dist/.gitkeep`, `/web/node_modules/`, `/web/build/`, `/web/.svelte-kit/`, `/web/test-results/`, `/web/playwright-report/`); `scripts/gate.sh` (web step); `deploy/Dockerfile` (`web` stage, allow-list, copy into `internal/webui/dist/`); `deploy/context.sh` (include tracked `web/` files); `scripts/webui.sh` (new: `npm ci && npm run build` in `web/`, then replace `internal/webui/dist/*` except `.gitkeep` with `web/build/*` — for local Go builds with the real UI).
- Test: `internal/webui/webui_test.go`, `web/src/lib/api/client.test.ts`.

**Interfaces — Produces:**
- `web/src/lib/api/client.ts`: `export const api = createClient<paths>({ baseUrl: '', credentials: 'same-origin' })` plus `export type Problem = { status: number; title?: string; errors?: { path?: string; code: string; message: string }[]; findings?: { check: string; subject: string; message: string }[] }` and `export function problemOf(res: Response, body: unknown): Problem | null` (null for 2xx).
- `webui.Handler()`: serves `dist/` when `dist/index.html` exists, else `placeholder.html` for every UI path; CSP = `default-src 'self'; script-src 'self' <'sha256-…' per inline script of the served index>; frame-ancestors 'none'` (`script-src` lists only `'self'` when there is none).

**Gate web step** (runs when `web/` or `internal/api/openapi.json` differs from main, like the dhcpd step; `--web` forces, `--no-web` skips): in `web/`: `npm ci --no-audit --no-fund`, `npm run gen:api` then `git diff --exit-code -- src/lib/api/schema.d.ts` (ruling 10b-7), `npm run check`, `npm run test`, `npm run build`.

**Dockerfile:** new first stage `FROM node:24.<x>.<y>-alpine@sha256:<digest> AS web` (resolve the current 24.x patch and its index digest with `docker buildx imagetools inspect node:24-alpine`; record the date and command in the header comment as for the Go images): `WORKDIR /web`, `COPY web/ ./`, `RUN npm ci --no-audit --no-fund && npm run build`. ctxcheck allow-list: also allow `/ctx/web/*` (any file) and `/ctx/internal/webui/placeholder.html`, `/ctx/internal/webui/dist/.gitkeep`; `COPY web /ctx/web` in ctxcheck is not needed (the web stage copies from the build context). Build stage: `COPY --from=web /web/build/ ./internal/webui/dist/` before `go build`.

- [ ] **Step 1: Failing tests**
  - `TestWebUIPlaceholderWhenNoDist`: handler over an FS without `dist/index.html` serves the placeholder with 200 for `/` and `/x/y`.
  - `TestWebUIInlineScriptHash`: an FS whose `index.html` holds `<script>boot()</script>` → CSP contains `'sha256-<base64 of sha256("boot()")>'`; an index without inline scripts → `script-src 'self';`.
  - Existing `TestWebUI*` and `TestServerV1NotUI` stay green (adapt fixtures to the new layout).
  - `client.test.ts`: `problemOf` returns null for 200; parses a 422 problem with `errors[0].path`; a 412 gives `status: 412`.
- [ ] **Step 2: Run, watch them fail.**
- [ ] **Step 3: Implement** all files above.
- [ ] **Step 4: Verify** — `scripts/gate.sh --web` green; `scripts/webui.sh && CGO_ENABLED=0 go build ./cmd/mooring-api` works; `MOORING_ALLOW_DIRTY=1 deploy/build.sh` builds both images (prints four lines); `git status --short` shows no build output.
- [ ] **Step 5: Commit** `web: SvelteKit scaffold, typed client, build in gate and image (leg 10b)`

### Task 3: Shell — theme, layout, draft bar, login

**Files:** Create in `web/src/`: `lib/theme.css` (design §5.2 tokens as CSS custom properties for light and dark), `lib/theme.ts` (toggle, `mooring-theme`), `lib/stores/session.ts`, `lib/stores/draft.ts`, `lib/components/{Header,DraftBar,Sidebar,LoginForm,LoginOverlay,ProblemList}.svelte`, `routes/+layout.svelte`, `routes/login/+page.svelte`. Tests next to them (`*.test.ts`).

**Behaviour:**
- On load: `GET /v1/session`; 401 → `/login`; 200 → the shell.
- Login: one password-type field "API token", `POST /v1/session {token}`; 204 → navigate to the page the user came from (default `/`); 401 → "Token not accepted"; the token variable is cleared right after the request (D7).
- Header: "⚓ Mooring", the instance label = the page's host name (`location.hostname`), the draft bar, the theme toggle (☾/☀), and "Log out" (`DELETE /v1/session` → `/login`).
- Draft bar: from `GET /v1/draft`: "Draft: N changes · M warnings" (N = `changes.length`, M = `warnings.length`; "No changes" when N = 0); buttons Diff (`/draft/diff`), Test (`/draft/test`), Deploy (`/deploy`), disabled when N = 0 except Diff. Refreshes after every successful write and on navigation.
- Sidebar (design §5.2 sketch): Global, Subnets, Reservations, Shared networks, Groups, Classes, Keys · Zones, Option defs, Peers, Profile, separator, Batch, Deployments, Drift. Items for pages not built yet (10c/10d) are shown disabled with the title "coming in a later leg".
- Any 401 from any request after login → `LoginOverlay` over the current page; after a successful login the overlay closes and the page keeps its state (Review Focus 1).
- `ProblemList`: renders a `Problem` (errors with path, L3 findings with check/subject/message).

- [ ] **Step 1: Failing tests** (vitest + testing-library, `fetch` mocked)
  - `DraftBar.test.ts`: 3 changes, 2 warnings → text "Draft: 3 changes · 2 warnings", Deploy enabled; 0 changes → "No changes", Deploy and Test disabled.
  - `LoginForm.test.ts`: 204 → navigates; 401 → shows "Token not accepted"; the request body holds the token and no storage API is called (spy on `localStorage.setItem`/`sessionStorage.setItem`).
  - `LoginOverlay.test.ts`: a form with typed text, then a 401 → overlay shown, the typed text still present after the overlay closes (Review Focus 1).
  - `theme.test.ts`: toggle sets `data-theme` on `<html>` and `localStorage['mooring-theme']`; absent key follows `prefers-color-scheme`.
  - `colours.test.ts`: no `.svelte` file under `src/` contains a hex colour literal (`/#[0-9a-fA-F]{3,8}\b/`); colours come from `theme.css` only (Review Focus 4).
- [ ] **Step 2: Run, watch them fail.** `cd web && npm run test`
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Gate green.**
- [ ] **Step 5: Commit** `web: shell, theme, draft bar, login (leg 10b)`

### Task 4: Draft, deploy, deployments, drift pages

**Files:** `web/src/routes/draft/diff/+page.svelte`, `draft/test/+page.svelte`, `deploy/+page.svelte`, `deployments/+page.svelte`, `deployments/[id]/+page.svelte`, `drift/+page.svelte`; `lib/components/{DiffView,Confirm,DeployResult}.svelte`; tests beside them.

**Behaviour (all API answers shown as returned; D1):**
- Diff: `GET /v1/draft/diff` → text diff (monospace, `+` green / `-` red via tokens) and the semantic list; a Discard button → `Confirm` ("Discard all N draft changes?") → `DELETE /v1/draft` with `If-Match`.
- Test: `POST /v1/draft/validate` → "dhcpd -t passed" or the problem lines.
- Deploy (mockup 10b-03 part 2): diff, a fresh validate result run on page open, warnings from `GET /v1/draft`, explanation text, **Deploy now** → `POST /v1/deployments` with `If-Match`; button disabled from click until the answer (Review Focus 2); then `DeployResult`: "Applied" + deployment id + backup name, "Recorded (no file change)" for record-only, or the failed step and the API's message (Review Focus 3).
- Deployments: `GET /v1/deployments` table (id, started, status, revision, backup); detail page `GET /v1/deployments/{id}`; **Restore** → `Confirm` → `POST /v1/deployments/{id}/restore` with `If-Match` → `DeployResult`.
- Drift: `GET /v1/drift` → "No drift" or the masked semantic diff and both SHA-256s; **Reconcile** (shown only when drift) → `Confirm` → `POST /v1/reconcile` → its answer.

- [ ] **Step 1: Failing tests**
  - `deploy.test.ts`: two clicks on Deploy now → one `fetch` to `/v1/deployments`; button disabled while pending; a 201 applied answer → "Applied" with the backup name; a failed-at-test problem → shows the step and message, never "Applied".
  - `diff.test.ts`: renders `+`/`-` lines with the add/remove classes; Discard sends `DELETE /v1/draft` with `If-Match` only after confirming.
  - `deployments.test.ts`: list renders rows; Restore sends the POST only after confirming.
  - `drift.test.ts`: `drift: false` → "No drift", no Reconcile button; `drift: true` → diff and Reconcile.
- [ ] **Step 2–4:** fail, implement, gate green.
- [ ] **Step 5: Commit** `web: diff, test, deploy, deployments, drift pages (leg 10b)`

### Task 5: Global settings page

**Files:** `web/src/routes/global/+page.svelte`, `lib/components/{OptionsEditor,StatementsEditor,FieldError}.svelte`; tests beside them.

**Behaviour:** `GET /v1/global` → full page (breadcrumb "Global"): parameters as typed inputs per the OpenAPI schema; options list (name, value, ✎ edit, ✕ delete, + option); statements list (+ statement, ✕); comments read-only. Edits: parameters → `PATCH /v1/global`; option set → `PUT /v1/global/options/{name}`; option delete → `DELETE …/{name}`; statements → `POST`/`DELETE /v1/global/statements` — each with `If-Match`, each an **Apply to draft** action (ruling 10b-9). After success: update the page from the answer, store the new `ETag`, refresh the draft bar, show the answer's `warnings`/`effects`. A refusal: `FieldError` under the field its `path` names; the rest of the page unchanged (Review Focus 5).

- [ ] **Step 1: Failing tests**
  - `global.test.ts`: renders parameters and options from a fixture answer; editing an option sends `PUT /v1/global/options/<name>` with `If-Match` = the page's ETag; a 422 with `errors[0].path = "value"` shows the message under that option and leaves other options as they were; a 412 shows "The draft changed elsewhere — reload" and keeps the typed value.
- [ ] **Step 2–4:** fail, implement, gate green.
- [ ] **Step 5: Commit** `web: global settings page (leg 10b)`

### Task 6: End-to-end acceptance and docs

**Files:** Create `web/e2e/shell.spec.ts`, `web/playwright.config.ts` (`baseURL` from `MOORING_E2E_URL`, `ignoreHTTPSErrors: true`, one worker, Chromium only); `deploy/e2e/webui_test.go`. Modify `deploy/README.md` (new section "Web UI": URL `https://<host>:<port>/`, trusting the self-signed certificate on macOS/Linux/Windows with the fingerprint check, login with the API token, logout), top-level `README.md` (one line: the web UI).

**Interfaces — Consumes:** the e2e harness `startE2E` (`deploy/e2e/e2e_test.go:268`), which builds the image with `deploy/build.sh` (now with the UI) and creates a token.

**`TestEndToEndWebUI`** (skips unless `MOORING_E2E=1`, like the others; also skips with a clear message when `npx` is not on PATH): start the stack, then run `npx playwright test` in `web/` with `MOORING_E2E_URL=<e.base>` and `MOORING_E2E_TOKEN=<e.token>` in the environment (never printed: scrub as `e.scrub` does), and fail with Playwright's output on a non-zero exit.

**`shell.spec.ts`:** open `/` → redirected to `/login`; log in with the token; draft bar says "No changes"; Global → set a global option the e2e fixture lacks (the brief names it from `e2eFixture`) → Apply to draft → draft bar "Draft: 1 change"; Diff shows the new line; Test shows "dhcpd -t passed"; Deploy now → "Applied"; Deployments lists it first; toggle dark theme and back; Log out → `/login`; a reload stays on `/login`.

- [ ] **Step 1:** write the spec and the Go test; run `MOORING_E2E=1 go test ./deploy/e2e -run WebUI -v` and see it fail before the pieces are in place (or, if everything already exists, see it pass and say so in the report).
- [ ] **Step 2:** fix only test-side problems here; a product bug found here is reported as DONE_WITH_CONCERNS with the failing step, not patched in this task.
- [ ] **Step 3:** docs.
- [ ] **Step 4:** gate green; the e2e run green.
- [ ] **Step 5: Commit** `web: end-to-end acceptance and web UI docs (leg 10b)`

---

Close-out (controller, not a task): whole-branch sonnet review (security focus: D7, CSP, CSRF use), then `mooring-checkpoint`.
