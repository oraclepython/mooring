# Leg 6a: Store and API Core — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Mooring keeps its configuration in a store of revisions and exposes a draft, validated changes, effects, diffs, import and export over an authenticated REST API, with global and reservation resources as the first regions.

**Architecture:**
- `internal/store`: the `Store` interface plus its ent/SQLite implementation and migrations.
- `internal/validate`: L1 and L2, and the masked-secret guard.
- `internal/draft`: the write pipeline with L3 baseline-relative, effects, diff and batches.
- `internal/api`: HTTP handlers, auth, problem+json, audit and OpenAPI.
- `cmd/mooring-api`: `serve` and `token create`.

**Tech Stack:**
- Go 1.27.
- `entgo.io/ent`, with the Atlas Go library at development time only.
- `modernc.org/sqlite` (pure Go).
- `github.com/google/uuid` (UUIDv7).
- Standard library `net/http` routing, `log/slog` and `crypto/tls`.

**Spec:** [docs/design/leg-06a-store-api-core.md](../design/leg-06a-store-api-core.md) (binding; read first). Architecture §6, §7, §8, §12.

## Global Constraints

- **Branch and commits:**
  - Work on branch `leg/6-store-api`; never commit to `main`; do not push.
  - Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths only.
- **Secrets and test data:**
  - Never read, print or quote anything under `template/`. Live-file tests report counts only.
  - The TSIG secret never appears in a response, log line, audit row, problem detail or diff. `"[REDACTED]"` in any write body gives a 400 and nothing is stored. A PATCH that omits `secret` keeps it.
- **Database:**
  - No cgo. The SQLite driver is `modernc.org/sqlite`, opened via `database/sql` and wrapped with `entsql.OpenDB(dialect.SQLite, db)`.
  - DSN pragmas: `foreign_keys(1)`, `journal_mode(WAL)`, `busy_timeout(5000)`.
  - Every write goes through the ent client. No raw-SQL writes and no triggers, except the migration runner.
  - Revision IDs are UUIDv7 strings. Revisions are never updated or deleted.
- **Writes and validation:**
  - Writes need `If-Match: "<revision id>"`: missing gives 428, stale gives 412.
  - A refused write leaves the draft (head revision and change list) unchanged.
  - Only `render.SelfCheck` output is ever hashed, stored or written; never bare `Render` output, never client text.
  - L3 is baseline-relative by `Finding.ID`: an Error not in the base's findings refuses. Pre-existing Errors are returned and logged at error level. Warnings are returned and logged at warning level.
- **API conventions:**
  - Base path `/v1`. Errors are `application/problem+json` (RFC 9457).
  - Auth is `Authorization: Bearer` on everything except `GET /v1/health`.
  - Target-agnostic: no ns10 names, addresses or paths in non-test code.
- **Quality:**
  - Every exported identifier has a doc comment.
  - Gate: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./...` once at close-out.
  - Generated ent code (`internal/store/ent/`, except `schema/`) is never hand-edited; if staticcheck flags generator output, exclude that directory in `staticcheck.conf`, nothing else.

## Review Focus

1. **The secret leaks nowhere.** Import the ns10 fixture, which has a key. Then sweep every endpoint's response, every log line, every audit row and both diffs for the secret. Task 6 and Task 10.
2. **A refused write changes nothing.** L1, L2 and L3 refusals, a batch that fails at its last operation, and an injected store error mid-transaction must all leave the head revision ID and change list unchanged. Task 3 and Task 9.
3. **Injection through text fields.** A statement or value with `;`, `}`, a newline, a `#` comment or a nested block is refused at L2, never applied. Task 3.
4. **Baseline-relative blocking.** A pre-existing Error (e.g. a C6 gap in the base) does not block an unrelated change. A change that introduces an Error is refused. Renaming a host that carries a pre-existing finding is not refused because of it. Task 3 and Task 8.
5. **Stale and missing preconditions.** Two clients write from the same ETag: the second gets 412, and nothing it sent is stored. A write without If-Match gets 428. Task 5 and Task 7.

---

### Task 1: Store schema, migrations, Store interface

**Files:**
- Create `internal/store/store.go` (interface and types).
- Create `internal/store/ent/schema/*.go` and the generated `internal/store/ent/`.
- Create `internal/store/sqlite.go` (open, migrate, implementation).
- Create `internal/store/migrations/*.sql` (embedded) and `internal/store/migrate.go` (runner).
- Create `internal/store/gen/main.go` (development tool: writes migration files from the ent schema with the Atlas Go library).
- Tests: `store_test.go`, `migrate_test.go`.

**Interfaces (Produces):**
- `type Revision struct{ ID, ParentID string; Model []byte; ModelVersion int; RenderedSHA256 string; CreatedAt time.Time; Cause Cause; Summary string }`, where `Cause` is one of `import` or `draft`.
- `type Draft struct{ BaseID, HeadID string; Changes []Change }` and `type Change struct{ Seq int; Method, Path, Summary, Result string; RevisionID string }`.
- `type Store interface`, with these methods:
  - `Empty(ctx) (bool, error)`
  - `Import(ctx, rev Revision) (Revision, error)`: refuses unless empty; sets base = head = the new revision.
  - `Draft(ctx) (Draft, error)`
  - `Revision(ctx, id) (Revision, error)`
  - `Revisions(ctx) ([]Revision, error)`: newest first, without the model.
  - `Commit(ctx, expectHead string, rev Revision, ch Change) (Draft, error)`: one transaction; `ErrStale` if the head moved.
  - `Reset(ctx, expectHead string) (Draft, error)`
  - `Audit(ctx, AuditEntry) error`
  - `TokenCreate(ctx) (id, plaintext string, err error)`
  - `TokenCheck(ctx, plaintext) (id string, ok bool, err error)`
  - `TokenDelete(ctx, id) error`
- `func Open(ctx, dir string) (*SQLite, error)`: creates `dir` with mode 0700 and `mooring.db` with mode 0600, then migrates.
- `var ErrStale, ErrNotEmpty, ErrNotFound`.

**Tests:**
- A fresh `Open` migrates to the latest `schema_version`. A second `Open` is a no-op.
- The migrated schema equals ent's schema (Atlas diff is empty).
- IDs are UUIDv7 and sort by creation.
- `Commit` with a stale head returns `ErrStale` and writes nothing.
- A failure injected after the revision insert rolls the change back.
- No method updates or deletes a revision. Pin this with a test that every revision row is unchanged after a run of `Commit`/`Reset` calls.
- Token: the plaintext is 256-bit random and the stored value is its SHA-256. `TokenCheck` compares in constant time (`subtle.ConstantTimeCompare`).
- File modes are 0700 for the directory and 0600 for the database.

**Commit:** "store: ent/SQLite store, revisions, draft, migrations (leg 6a)".

### Task 2: L1 value parsers and the masked-secret guard

**Files:** create `internal/validate/values.go`, `secret.go`, `problem.go`; tests.

**Interfaces (Produces):**
- `type FieldError struct{ Path, Code, Message string }` and `type Errors []FieldError`, which has `Error()`.
- These parsers return the model `Value` types:
  - `ParseMAC(path, s string)`: accepts `aa:bb:…`, `AA-BB-…` and `aabb.ccdd.eeff`; returns the canonical lower-case colon form.
  - `ParseIPv4`
  - `ParseHostName`: an RFC 1123 label or dotted name.
  - `ParseClientID`: quoted text, or hex octets like `01:aa:…`.
  - `ParseUint(path, s, min, max)`
- `func RefuseMasked(path string, v any) Errors`: walks any decoded model item or tree by reflection and reports each `model.Secret` equal to `model.Redacted`.

**Tests:**
- A table of good and bad values for each parser.
- A Secret equal to `Redacted` nested inside a Group's Key is found and reported with its path.
- No message echoes the input value in full for secrets.

**Commit:** "validate: L1 values, masked-secret guard (leg 6a)".

### Task 3: L2 statement text, and the write pipeline

**Files:** create `internal/validate/grammar.go`, `internal/draft/draft.go`, `internal/draft/l3.go`; tests.

**Interfaces (Produces):**
- `func ParseOption(scope Kind, text string) (model.Option, error)` and `func ParseStatement(scope Kind, text string) (any, error)` (a `model.GlobalItem` or `model.HostItem` per scope).
  - Each wraps `text` in a synthetic region of `scope` (Global, Host).
  - It runs lexer → CST → catalogue `Check` → model import.
  - It requires exactly one item of the expected kind. Anything else is a 422 whose message names where the statement is allowed (`catalogue.Lookup`).
- `type Pipeline struct{ Store store.Store; mu sync.Mutex }` with `func (p *Pipeline) Apply(ctx, ifMatch string, desc ChangeDesc, edit func(*model.Model) error) (Result, error)`. In order:
  1. Load the head.
  2. Decode a deep copy.
  3. Run `edit`.
  4. `Validate`.
  5. L3.
  6. `SelfCheck`.
  7. `Commit`.
- `type Result struct{ Draft store.Draft; ETag string; Effects []Effect; Warnings []model.SemanticFinding; PreExisting []model.SemanticFinding }`.
- `func NewFindings(base, next []model.SemanticFinding, renames map[string]string) []model.SemanticFinding`: the Errors in `next` whose ID is not in `base`. Each `renames` pair maps `Host(old)` to `Host(new)` in base IDs before comparing.
- `var ErrPrecondition` (stale ETag, maps to 412) and `ErrNoPrecondition` (missing, maps to 428). `type Refusal struct{ Status int; Errors validate.Errors; Findings []model.SemanticFinding }`.

**Tests:**
- Injection: `"7200; } host x {"`, `"7200\nhost x"`, `"7200 # c"`, `"7200 }"` and an empty string are each refused at L2.
- A valid option parses to the same `model.Option` an import of the same line gives.
- A refusal at each stage (L2, Validate, L3, SelfCheck, Commit error) leaves the head ID unchanged.
- A pre-existing C6 Error in the base does not block an unrelated edit; adding a reservation that creates a new C6 gap is refused.
- A rename with a pre-existing `S-dup-mac:Host(a)` is not refused when renaming a to b.
- Concurrent `Apply` calls from the same ETag: exactly one succeeds and the other gets `ErrPrecondition`.

**Commit:** "draft: write pipeline with L2 and baseline-relative L3 (leg 6a)".

### Task 4: Effects and diffs

**Files:** create `internal/draft/effects.go` and `internal/draft/diff.go`; tests.

**Interfaces (Produces):**
- `type Effect struct{ Subject, Key, Old, New string; Conditional bool; Kind EffectKind }`, where `Kind` is one of `changed`, `added`, `removed` or `moved-subnet`.
- `func Effects(base, head *model.Model) ([]Effect, error)` uses `semantic.Effective` per host (by name) and pool (by subnet plus range). Values are secret-masked.
- `func TextDiff(base, head *model.Model) (string, error)` is a unified diff of the two **masked** renders. Use `Masked()` then `Render`: display only, never written.
- `func SemanticDiff(base, head *model.Model) ([]equiv.Change, error)` runs `equiv.Diff` on masked models.

**Tests:**
- Changing the global `domain-name-servers` yields an Effect for every host and pool that inherits it, and none for hosts that override it. Use the ns10 fixture: subnets 30 and 40 override it.
- A host whose fixed-address moves to another subnet gives `moved-subnet`.
- A conditional value is marked `Conditional`.
- Both diffs of the ns10 fixture contain no secret (assert the fixture's secret string never appears) and are empty when base = head.

**Commit:** "draft: effects and diffs (leg 6a)".

### Task 5: Server, TLS, auth, problem+json, audit

**Files:** create `cmd/mooring-api/main.go`, `internal/api/server.go`, `auth.go`, `problem.go`, `audit.go`, `etag.go`, `tls.go`; tests.

**Interfaces (Produces):**
- `func New(cfg Config, st store.Store, p *draft.Pipeline, log *slog.Logger) http.Handler`.
- `type Config struct{ Listen, DataDir string; TLSHosts []string; MaxBody int64 }`. It is read from flags and `MOORING_LISTEN`, `MOORING_DATA`, `MOORING_TLS_HOSTS`; `MaxBody` defaults to 4 MiB.
- `func EnsureCert(dir string, hosts []string) (tls.Certificate, fingerprint string, err error)` generates an ECDSA P-256 certificate valid for 825 days. The key file has mode 0600.
- `mooring-api serve` logs the listen address and the certificate fingerprint. `mooring-api token create` prints the token once to stdout and nothing else.
- Middleware does auth, the body limit, audit (time, token ID, method, path, status) and JSON `slog` request lines carrying no bodies.
- `func writeProblem(w, status, title string, errs validate.Errors, findings []model.SemanticFinding)`.
- ETag helpers: `etag(id) string` gives `"\"<id>\""`, and `ifMatch(r) (string, error)`.
- `GET /v1/health` returns `{"status":"ok"}` with no auth and no details.

**Tests:**
- 401 when the token is missing or wrong, with a body that has no details.
- Health works without auth.
- A body over `MaxBody` gets 413.
- The audit row has no body.
- The certificate is reused on a second start, and the fingerprint is stable.
- Every log line is valid JSON and never contains a request body: send a body with a marker string and assert it is absent from the logs.
- 428 without If-Match and 412 with a stale one, via a test route.

**Commit:** "api: server, TLS, auth, audit, problem+json (leg 6a)".

### Task 6: Import, export, revisions, draft endpoints

**Files:** create `internal/api/import.go`, `export.go`, `revisions.go`, `draft.go`; tests.

**Interfaces:**
- `POST /v1/import`, with a `text/plain` body (a dhcpd.conf):
  - `model.FromFile`; refuse a key secret equal to `Redacted`; `SelfCheck`; `store.Import`.
  - 201 with the ETag and the import report: Verbatim count and positions, checker finding IDs, and semantic findings. Each `ddns-txt` Verbatim is listed as a warning.
  - 409 when the store is not empty; 422 when import refuses.
- `GET /v1/export` returns the masked model JSON.
- `GET /v1/revisions` lists metadata; `GET /v1/revisions/{id}` returns metadata plus the masked model.
- `GET /v1/draft` returns the changes, effects, warnings and pre-existing findings (pre-existing Errors are logged at error level, warnings at warning level), with the ETag.
- `GET /v1/draft/diff` returns `{text, semantic}`.
- `DELETE /v1/draft` takes If-Match and returns head to base.
- `?view=deployed` on reads uses the base.

**Tests:**
- The **acceptance flow** for ns10: import the ns10 fixture through the API, then export; the export decodes and `equiv.Diff`s empty against the fixture (masked on both sides). The second import gives 409.
- **Secret sweep:** import the fixture, call every GET in this task, collect bodies and logs, and assert the fixture's secret string appears nowhere.
- `ddns-txt` warnings: the count equals the number of `ddns-txt` lines in the fixture.

**Commit:** "api: import, export, revisions, draft endpoints (leg 6a)".

### Task 7: Global endpoints

**Files:** create `internal/api/global.go` and tests.

**Interfaces:**
- `GET /v1/global` returns `{options:[{space,name,op,value}], statements:[{keyword,text}], comments}`. Values are canonical text, secrets masked.
- `PATCH /v1/global` takes `{options?, statements?}` as whole-list replacements. Each element goes through L2 `ParseOption`/`ParseStatement(Global, …)`.
- `PUT /v1/global/options/{name}` takes `{"value": "…", "op": "option|supersede|default|prepend|append"}` and replaces or adds. `DELETE /v1/global/options/{name}` gives 404 when absent.
- `POST /v1/global/statements` takes `{"statement": "default-lease-time 7200", "replace"?: "default-lease-time 3600"}` and adds or replaces. `DELETE /v1/global/statements` takes `{"statement": "…"}`.
- Every write returns 200 with the new ETag, the resource, `effects`, `warnings` and `pre_existing`.
- A new item is placed after the last item of the same kind in Global, keeping file order; position is never used as an identifier.

**Tests:**
- A round trip for each endpoint on the ns10 fixture.
- Setting `domain-name-servers` returns Effects (Task 4 case).
- A statement not allowed in Global gives 422 naming where it is allowed.
- A stale ETag gives 412 and the draft is unchanged.
- `?view=deployed` still shows the base after a write.

**Commit:** "api: global endpoints (leg 6a)".

### Task 8: Reservation endpoints

**Files:** create `internal/api/reservations.go` and tests.

**Interfaces:**
- The reservation JSON:

  ```json
  {"name": "…", "mac": "…", "client_id": "…", "fixed_addresses": ["…"],
   "options": [{"space": "…", "name": "…", "op": "…", "value": "…"}],
   "statements": [{"keyword": "…", "text": "…"}],
   "parent": "…", "comments": []}
  ```

  `parent` is read-only: the key path of the enclosing region.
- `GET /v1/reservations` lists hosts found anywhere in the model, in model order. `GET /v1/reservations/{host}` returns one; 404 when absent.
- `POST /v1/reservations` places the host at the top level, after the host with the nearest lower fixed-address, otherwise after the last host, otherwise at the end of Global. A duplicate exact name gives 409.
- `PATCH /v1/reservations/{host}` edits fields in place wherever the host is declared. A `name` change is a rename: it passes the rename to L3 (`renames`) and keeps the host's position.
- `DELETE /v1/reservations/{host}` removes the host.
- `…/{host}/options/{name}` and `…/{host}/statements` work as for global, with scope Host.

**Tests:**
- Adding a reservation in an ns10 subnet places it between its address neighbours, and render shows it there.
- A bad MAC gives 400 with path `mac`.
- A duplicate MAC on the same shared network gives 422 `S-dup-mac`. The same MAC across shared networks is accepted (leg 5b R10).
- **Rename** with a pre-existing finding on the host is accepted (Review Focus 4).
- A host nested in a group (from `features.conf`) is edited in place, and its `parent` is shown.
- Deleting the last reservation of a subnet with DDNS on leaves no new C6 finding.

**Commit:** "api: reservation endpoints (leg 6a)".

### Task 9: Batches

**Files:** create `internal/api/batch.go` and tests.

**Interfaces:**
- `POST /v1/draft/batch` takes `{"operations": [{"method": "…", "path": "/v1/…", "body": {}}]}` with `If-Match`. Only `/v1/global…` and `/v1/reservations…` paths are allowed in 6a; any other path gives 422.
- Handlers are reused through an internal `edit` form of each endpoint, not by HTTP self-calls.
- Validation runs in two phases:
  - L1 and L2 per operation; errors carry the operation index.
  - Operations are applied in order to one copy. L3 and `SelfCheck` run once. One revision and one change row (with the operation count) are written.
- The whole batch is refused when an operation:
  - targets an entity an earlier operation deleted;
  - sets a field an earlier operation set;
  - undoes an earlier operation, e.g. adds what an earlier one removed.

**Tests:**
- Swapping two hosts' fixed addresses in one batch is accepted, although each single PATCH would be refused (C4).
- A failure at the last operation leaves the head ID unchanged.
- Each of the three refusal rules.
- The result carries effects for the whole batch.

**Commit:** "api: batches (leg 6a)".

### Task 10: OpenAPI, Postman smoke run, close-out

**Files:** create `internal/api/openapi.json` (embedded) and `internal/api/openapi_test.go`. Update `docs/design/leg-06a-store-api-core.md` §6 Results and §7 Notes for later legs.

**Steps:**
- **OpenAPI 3.1:** every route in this leg with its request and response schemas, the problem+json schema, and bearer auth. The test fails if a registered route is missing from the spec or the spec names an unregistered route.
- **Postman CLI smoke run.**
  - Start `mooring-api serve` locally on a temporary data directory with a test token.
  - Import the OpenAPI file as a collection, or write `testdata/postman/mooring-6a.json` covering health, import (fixture), the global and reservation reads, one write with If-Match, and the diff. Run it with `postman collection run` against the local instance.
  - Report pass and fail counts only. **Never against ns10.**
- **Gate:**
  - the full gate;
  - `go test -count=1 ./...`;
  - `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...`;
  - the live test, counts only.
- **Docs:** add §6 Results (what was built, the acceptance results, the secret sweep) and §7 Notes for later legs (6b regions on the same pipeline; leg 8 adds `deployments`/`backups` and moves the base on deploy; the `ddns-txt` test in leg 8). Set Status to "built, awaiting Dan's review".
- **Commit:** "leg 6a: OpenAPI, smoke run, notes, status". Stop.
