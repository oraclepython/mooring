# Leg 8c: reconcile, DDNS feedback, audit — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Resolve drift through the API, report DDNS failures from dhcpd's log, stop the 401 audit flood, and close the deferred 8b items.

**Architecture:** Drift moves to a semantic comparison in `internal/live`; `POST /v1/reconcile` reuses the import path; the helper gains one bounded read-only op; audit gets aggregation and a retention sweep.

**Tech Stack:** Go 1.27, ent/SQLite, the helper protocol, the pinned dhcpd image for e2e.

**Spec:** `docs/design/leg-08c-reconcile-ddns.md` (binding); architecture §9.4; 8b notes §6 and its final review N1, N2, M2, M5, M7, M10.

## Global Constraints

- **Branch:** `leg/8c-reconcile-ddns`. Never commit to `main`. Do not push.
- **ns10 is never touched.** `DOCKER_CONTEXT=default` on every docker command; leave no containers, networks or volumes.
- **Secrets:** never read `template/`. No TSIG secret or token in any response, log, audit row, deployment row, helper output or test output; DDNS log lines are masked (helper regex and the API's literal known values).
- **Helper boundary:** the new op takes only `since` (RFC 3339, within 7 days, not in the future); returns at most 200 matching lines; never raw log text that does not match a DDNS-failure pattern.
- **Never a silent failure;** every refusal names its code.
- **Code rules:** target-agnostic; every exported identifier has a doc comment; TDD with a behavioural RED.
- **Gate:** `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./...`; Tasks 2, 4, 5 also `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/...`.
- **Commits:** each message ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths.

## Review Focus

1. **A hand edit that changes only a comment** is drift (comments are content) and blocks deployment; one that changes only whitespace or ordering of equivalent layout is not. Task 1 tests both.
2. **Reconcile of a live file that does not round-trip or adds L3 errors** is refused (422) and changes nothing. Task 1.
3. **A DDNS log line that quotes a key or secret** is masked. Task 2.
4. **401 flood:** 10 000 unauthenticated requests add at most one audit row per minute. Task 3.
5. **The semantic drift rule** must not let a file with a different TSIG secret through as "equal". Task 1.

---

### Task 1: Semantic drift and `POST /v1/reconcile`

**Files:** `internal/live/*` (+ tests), `internal/draft/*` (reconcile under the pipeline lock, refused while deploying), `internal/store/*` (revision cause `reconcile`), `internal/api/` (route, problem codes, OpenAPI, secret sweep)

**Interfaces:** `func live.SemanticallyEqual(base *model.Model, liveBytes []byte) (equal bool, parseErr error)` (equiv.Diff empty incl. comments, and `draft.SecretChanges` empty); `GET /v1/drift`, deploy and restore drift checks switch to it (`GET /v1/live`'s `rendered_equal` stays a byte comparison, as a separate field); `func (p *Pipeline) Reconcile(ctx, ifMatch string, live []byte) (Result, error)`.

- [ ] **Step 1: Failing tests:** `TestDriftLayoutOnlyIsNotDrift` (re-indented live file → drift false; deploy proceeds); `TestDriftCommentChangeIsDrift`; `TestDriftSecretChangeIsDrift`; `TestReconcileRecordsRevision` (hand edit adds a host → 201, revision cause `reconcile`, parent = old base, drift false, draft empty); `TestReconcileNoDrift` (200 changed:false); `TestReconcileNeedsEmptyDraft` (409); `TestReconcileRefusesBadFile` (unparseable → 422 `live_unparseable`; new L3 error → 422; nothing changed); `TestReconcileWhileDeploying` (409); `TestReconcileAfterRestoreUnrecorded` (resolves the 8b case).
- [ ] **Step 2–4:** run (FAIL), implement, run (PASS), gate.
- [ ] **Step 5: Commit** `api: semantic drift and reconcile (leg 8c)`.

### Task 2: DDNS feedback

**Files:** `internal/helperproto/*`, `cmd/mooring-helper/*`, `internal/deploy/*` (Helper interface gains `DDNSLog`), `internal/api/` (`GET /v1/ddns`, `ddns_failures` on deployments, OpenAPI), `deploy/e2e/*`

**Interfaces:** helper op `ddns-log` `{since}` → `{ok, lines: [{time, line}]}`; patterns from dhcpd 4.4.3-P1's DDNS failure messages (cite `server/ddns.c` / `common/dns.c` message texts in a comment; verify against the pinned image where possible).

- [ ] **Step 1: Failing tests:** helper: `TestDDNSLogFiltersAndMasks` (fake Engine logs with mixed lines → only failure lines, secrets masked), `TestDDNSLogRejectsBadSince` (missing, future, > 7 days, malformed), `TestDDNSLogCap200`; API: `TestDDNSEndpoint` (default since = last applied deployment's start), `TestDeploymentDDNSCount`, secret sweep; e2e (gated, best effort): point a zone at an unreachable DNS server, obtain a lease with a client container on the e2e bridge, expect a failure line in `GET /v1/ddns`; if no lease can be obtained in the harness, the unit tests cover it and the report says so.
- [ ] **Step 2–4:** run (FAIL), implement, run (PASS), gate (+ e2e).
- [ ] **Step 5: Commit** `helper, api: DDNS failure feedback (leg 8c)`.

### Task 3: Audit: 401 aggregation and retention

**Files:** `internal/api/audit.go` (+ tests), `internal/store/*` (aggregate row; prune), `cmd/mooring-api/main.go` (daily sweep; `MOORING_AUDIT_RETENTION_DAYS`)

- [ ] **Step 1: Failing tests:** `TestUnauthenticatedAggregated` (1000 bad requests in one minute → ≤ 1 row with the count, 401 still answered); `TestAuditRetention` (old rows pruned, newer kept, 0 = keep); `TestRetentionNeverTouchesRevisions`.
- [ ] **Step 2–4:** run (FAIL), implement, run (PASS), gate.
- [ ] **Step 5: Commit** `api: audit aggregation and retention (leg 8c)`.

### Task 4: 8b carries

**Files:** as each item needs.

- [ ] Items, each with a failing test first: **N1** (SIGTERM drain loops while `Deploying()` up to the budget, covering a deploy still in its prepare step); **N2** (helper: a stopping flag checked after acquire, queued requests refused "helper stopping"); **disconnect regression** (cancel the request context during a blocked fake restart → row ends `applied`); **M2** (Rollback ok + Draft read failure reported apart from "not recorded"); **M5** (precise problems when the draft read or `DeploymentUpdate` fails after success); **M7** (`helper-run` mounted `:ro` in `mooring-api`; verify connect works in the e2e, else revert and note why); **M10** (restore puts the backup back by hard link + rename, no new blocks; fall back to copy if linking fails).
- [ ] Gate + e2e. **Commit** `deploy, api: 8b carries (leg 8c)`.

### Task 5: End to end, README, close-out

- [ ] `TestEndToEndReconcile` (gated): deploy, hand-edit the live file on the host (add a host), `GET /v1/drift` true, deploy refused 409, `POST /v1/reconcile` 201, drift false, deploy a further change works; a layout-only re-indent is not drift.
- [ ] README: drift section (semantic rule), reconcile steps (needs Dan's go on ns10), `GET /v1/ddns`, audit retention variable; upgrade from 8b (no new variables required; optional retention).
- [ ] Postman additions, run locally; record counts.
- [ ] Docs §5 Results, §6 Notes, Status "built, awaiting Dan's review". Full gate + e2e. **Commit** `leg 8c: end to end, README, notes, status`. Stop.
