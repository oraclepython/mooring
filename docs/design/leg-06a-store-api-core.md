# Leg 6a: store and API core — design notes

Status: **approved by Dan**, 2026-11-21. Branch `leg/6-store-api`.
Implements §6, §7 (L1–L3), §8.1 and the core of §8.2–§8.4 of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)) over the leg-5
model and semantics. The task plan is
[docs/plans/leg-06a-store-api-core.md](../plans/leg-06a-store-api-core.md).

The markers are the same as in earlier documents: **(Dan)** and
**(Claude's call)**.

## 0. Splitting leg 6 (Dan, 2026-11-20)

Architecture leg 6 is split into two legs, each with its own branch, plan,
review and PR:

- **Leg 6a (this document): store and API core.** SQLite store, revisions, the
  draft, batches, L1–L3 (baseline-relative), effects, diff, import, export,
  revisions, auth, TLS, health, audit log, OpenAPI, and the first two region
  resources: **global** and **reservations**. **Accepted when:** API tests pass
  for every endpoint of this leg; the ns10 fixture is imported through the API
  and exported again with an empty semantic diff; no response, log line, audit
  row or diff ever contains the TSIG secret.
- **Leg 6b: remaining core regions.** Option definitions, keys, zones,
  subnets, pools, comments (the rest of the architecture's leg 6 row), on the
  6a framework.

## 1. Decisions (2026-11-20)

1. **Storage: ent over SQLite (Dan).** Data access goes through the `ent` ORM
   behind an `internal/store` interface; the API never sees ent types. The
   SQLite driver is the pure-Go `modernc.org/sqlite` (no cgo, architecture
   §2), opened through `database/sql` and wrapped with ent's SQL driver.
   Postgres stays possible later (a second dialect, a second migration
   directory, the same store tests). Dan chose ent over GORM after weighing a
   future in which Mooring becomes a full DHCP server with clustering:
   **replication would be an application-layer protocol, not a database
   feature (Dan).** ent's typed mutation hooks see every write, so they are
   the one place a future replication log would capture changes.
2. **Keeping that future open (Claude's call, cheap now):**
   - Every write goes through the ent client inside the store; no raw-SQL
     writes, no triggers, no logic in the database.
   - Revision IDs are **UUIDv7** (time-ordered, globally unique), not
     auto-increment integers, so independent nodes never mint the same ID.
     The ETag carries the UUID.
   - Revisions are append-only (architecture §6.3): never rewritten.
   - Clustering itself is **not** built in any planned leg; it is recorded in
     the architecture as a future direction.
3. **Masked secret on input: refuse (Dan).** `"[REDACTED]"` anywhere in a
   write body, however deeply nested, is a 400 and nothing is stored. A PATCH
   that omits `secret` keeps the stored one; a create or PUT requires a valid
   base64 secret. A real secret is base64 and can never contain `[` or `]`,
   so the rule is unambiguous. An import whose key secret is the redaction
   placeholder is refused the same way.
4. **One bearer token (Dan).** Stored as a SHA-256 hash, shown once at
   creation (`mooring-api token create`), rotated by creating a new one and
   deleting the old. The audit log records its ID. Named and read-only tokens
   are later work.
5. **`ddns-txt` (Dan).** The container DNS test runs in leg 8. Until then
   ns10's 34 `ddns-txt` lines stay `Verbatim`, listed as a warning in the
   import report.

## 2. Store (Claude's call within §6)

- **Tables in 6a:** `revisions`, `drafts`, `draft_changes`, `audit_log`,
  `tokens`, `schema_version`. `deployments` and `backups` come with leg 8.
- **`revisions`:** `id` (UUIDv7), `parent_id`, `model` (JSON text from
  `model.Model.MarshalJSON`, stored untouched), `model_version`,
  `rendered_sha256` (of the `render.SelfCheck` output), `created_at`, `cause`
  (`import`, `draft`; later `deploy`, `reconcile`, `rollback`), `summary`.
- **The draft:** one row: `base_revision_id`, `head_revision_id`. With no
  pending changes, head = base. Each accepted change writes a new revision
  (cause `draft`, parent = previous head) and a `draft_changes` row (sequence,
  method, path, a request summary without body values, result) in **one
  transaction**. `DELETE /v1/draft` sets head back to base and clears the
  changes.
- **Base.** The last deployed revision. Until leg 8 deploys anything, the
  import revision is the base: it *is* the live file.
- **Migrations.** Numbered SQL files embedded in the binary, applied at start
  by a small runner that records `schema_version`. The files are generated at
  development time from the ent schema with the Atlas Go library (no Atlas
  CLI needed); a test proves the migrated schema matches the ent schema.
- **SQLite settings:** WAL, foreign keys on, busy timeout; file mode 600 in a
  700 data directory.
- **Model versions.** `model_version` is checked on read; an unknown version
  is an error (upgrade functions are added when the model shape changes).

## 3. The write path (Claude's call within §7, §8)

Every write, alone or in a batch, runs the same pipeline on a copy of the
draft head, and the draft is unchanged unless every step passes:

1. **If-Match.** Required on writes: missing is **428**, stale is **412**
   (HTTP's own codes for preconditions; replaces the architecture's earlier
   "409", Claude's call). One writer at a time (a mutex around the pipeline,
   plus SQLite's own lock).
2. **L1 values.** Typed fields (MAC, IPv4, client ID, host name, integers,
   enums) are parsed with typed parsers; 400 with field paths and reasons.
   The masked-secret guard runs here.
3. **L2 grammar.** Option and statement text (`"value": "192.168.10.6"`,
   `"statement": "default-lease-time 7200"`) is parsed by the leg-1 to leg-5
   parser inside a synthetic region of the target type, and must produce
   **exactly one** item of the expected kind: text that smuggles a `;`, `}`,
   a block or a comment is refused. Placement and argument grammar come from
   the catalogue; 422 says where the statement *is* allowed.
4. **Apply** to the copy; `Model.Validate`.
5. **L3 semantics, baseline-relative (R24).** `semantic.Analyze` on the
   result. An Error finding whose `ID` is not among the base's findings
   refuses the change (422 with check, subject, message). Pre-existing Errors
   are returned, logged at **error** level on every draft view and diff
   (C6, Dan) and block nothing. When a change renames a host, the base's
   finding IDs for the old name are mapped to the new name first, so a rename
   never counts a pre-existing finding as new.
6. **Render self-check.** `render.SelfCheck` on the result; a failure is an
   internal error naming the first differing entity (secret masked). Only
   SelfCheck output is ever stored as the rendered hash or written anywhere.
7. **Commit** the revision and the change in one transaction.

**Effects** (computed after L3, returned with every accepted change and by
`GET /v1/draft`, never blocking): for every host and pool, the effective
values (`semantic.Effective`) of the base and the head compared key by key
(old → new, conditional marked), hosts and pools added or removed, and hosts
whose subnet changed. Host identity fields are effects too (R14, from
dhcpres's EFFECTS): a changed fixed-address list, hardware (MAC) or client
ID is reported under the keys `fixed-address`, `hardware` and `client-id`.
**Warnings** are the Warning-severity findings plus the
pre-existing Errors; leg 6a logs them at warning level (Dan) and returns them.

**Batches** (`POST /v1/draft/batch`, §8.4): L1 and L2 on every operation,
applied in order to one copy, L3 and SelfCheck once on the final state, one
revision. Refused as a whole when any operation fails, or when an operation
targets an entity an earlier one deleted, sets a field an earlier one set, or
undoes an earlier one. A POST of a host covers all its fields, so a later
PATCH or PUT of the same host in the batch is refused: put the fields in the
POST. Renames do not count as setting a field, so names can be swapped
through a temporary name; renaming a host back to a name it had in the batch
is an undo. At most 1000 operations per batch.

## 4. API (Claude's call within §8)

- `cmd/mooring-api`: `serve` and `token create`. Settings from flags and
  `MOORING_*` environment variables (listen address, data directory, TLS host
  names); no ns10 names or paths in code (target-agnostic).
- **TLS:** a self-signed ECDSA P-256 certificate generated at first start in
  the data directory (key mode 600); its SHA-256 fingerprint is logged for
  `moor` to pin.
- **Auth:** `Authorization: Bearer` on everything except `GET /v1/health`;
  the token hash is compared in constant time. 401 without details.
- **Errors:** `application/problem+json` (RFC 9457) with `errors` arrays as
  §8.1. Request bodies are size-limited.
- **Logging:** `log/slog` JSON to stdout; log lines carry IDs and paths,
  never bodies or values. The audit log records time, token ID, method, path
  and outcome.
- **Resources in 6a:**
  - Global: `GET/PATCH /v1/global`, `PUT/DELETE /v1/global/options/{name}`,
    `POST/DELETE /v1/global/statements`.
  - Reservations: `GET/POST /v1/reservations`,
    `GET/PATCH/DELETE /v1/reservations/{host}`, plus `…/options/{name}` and
    `…/statements` as for global. Hosts are found by name wherever they are
    declared and edited in place. A new reservation is placed at the top
    level, after the host with the nearest lower fixed-address (or after the
    last host), so ns10's ordering is kept.
  - Draft: `GET /v1/draft`, `GET /v1/draft/diff` (textual and semantic,
    secret masked), `DELETE /v1/draft`, `POST /v1/draft/batch`.
  - `POST /v1/import` (text body, only when the store is empty, else 409),
    `GET /v1/export` (masked model JSON), `GET /v1/revisions[/{id}]`,
    `GET /v1/health`, `GET /v1/openapi.json`.
  - Reads return the draft view; `?view=deployed` returns the base.
- **OpenAPI 3.1:** a hand-written description embedded in the binary; a test
  fails when a route is missing from it or it names a route that does not
  exist.

## 5. Open for Dan

None blocking. Leg 6b's plan follows 6a's approval.

## 6. Results

**Built:** SQLite store (migrations 0001, 0002) and the draft pipeline (L1-L3
checks, effects, persisted renames); `cmd/mooring-api` (`serve`, `token
create`, self-signed TLS, bearer auth, audit, slog); routes for import,
export, revisions, draft, draft diff, reset and `POST /v1/draft/batch`
(max 1000 operations), global and reservations (with options and
statements), health and an embedded OpenAPI 3.1 description at
`GET /v1/openapi.json`. `TestOpenAPIMatchesRoutes` fails on a route missing
from the spec or a spec path with no route (routes come from
`Server.Routes()`).

**Acceptance:**
- ns10 import then export: empty semantic diff (tests in `internal/api`).
- Secret sweep: no TSIG secret or token in responses, logs, audit rows,
  diffs or errors; `[REDACTED]` is refused in write bodies.
- Postman CLI 1.73 smoke run (`testdata/postman/mooring-6a.json`, local
  instance, temp data dir, no login needed): 7 requests, 8 assertions, 0
  failed. Covers health, import of `ns10-anon.conf`, global and reservation
  reads, a 428 without If-Match, a write with If-Match, and the diff.
- Gate: gofmt, vet and staticcheck clean; `go test ./...` and the
  `MOORING_DHCPD=1` run pass; the live conf test: 3 PASS, 0 SKIP.

**Controller rulings:**
- R1: `Effect` placeholder in T3, filled and moved by T4.
- R2: write handlers are decode, `editX`, `Pipeline.Apply`; batch reuses the edit funcs.
- R3: a masked model that Render refuses renders with a placeholder secret (unused so far).
- R4: Postman runs a local collection against the local instance only.
- R5: API writes never contain `include` (refused at L2).
- R6: an audit-write failure is logged and counted, never failing the request (known gap, not silent).
- R7: a secret-only change is reported as "secret changed", never the value.
- R8: import takes text/plain, application/octet-stream or no type; form-urlencoded is 415.
- R9: duplicate param/option in a scope is 409; ambiguous PUT/DELETE is 409; PATCH edits in place.
- R10: remaining items are listed read-only as `other` (400 `read_only` on write).
- R11: change renames are persisted (migration 0002) and composed for Effects.
- R12: POST /v1/reservations answers 201 with Location.
- R13: batch capped at 1000 operations (400 at `operations`).
- R14: host identity changes (address, hardware, client ID) are effects.
- R15: `"[REDACTED]"` (quoted or not) in any string of a write body, single or batch operation, is a 400 `masked_secret` at its JSON path; nothing is stored.
- R16: a write semantically identical to the head (empty `equiv.Diff`, no `SecretChanges`) commits nothing and answers 200 with the same ETag and `"changed": false`.
- R17: `comments` is read-only on every 6a write (reservation POST/PATCH, global PATCH, and the same in batch bodies): 400 `read_only`; comments stay visible in views and are kept on edits. Comment editing comes with 6b's comments endpoints.
- Token rotation: `mooring-api token list` (ID and creation time, never a hash) and `mooring-api token delete ID`; `serve` warns when no token exists.

## 7. Notes for later legs

- **6b:** regions (subnets, pools, groups) go on the same pipeline.
  Carried to 6b: MAC fields were ethernet-only (done in 6b Task 5: `hardware`),
  `fixed_addresses` is
  IPv4-only, and "secret changed" covers global keys only (not keys nested
  in groups).
- **6b:** comment anchors for an item that is the first of its region need
  a design: a before-comment on a subnet's first host re-reads as the
  subnet's section comment (found as a 500 self-check, now refused by R17).
- **6b:** write results for key writes must include `SecretChanges`, so a
  secret-only change is reported (R7) rather than looking like no change.
- **Leg 8:** adds `deployments` and `backups`, moves the base on deploy,
  and tests `ddns-txt`. Also: 401 audit flood and audit retention;
  `Pipeline.Deploy`/`SetBase` on the `Pipeline.Reset` pattern (under the
  pipeline lock, then retain base and head).
- **Conf-layer fix branch (proposed):** the server-parameter `= expression`
  form (dhcpd accepts it, import refuses it; confirmed with `dhcpd -t`).
  Duplicate `hardware` in imported hosts is not a gap: `dhcpd -t` refuses a
  second hardware statement too, and Mooring refuses it (L2 repeat).
  No duplicate-parameter check is needed: import already
  refuses repeated parameters (L2-repeat; only `authoritative` repeats).

## 8. Approved by Dan (2026-11-21)

Leg 6a and the rulings made during the build (R1–R17) were approved. The
conf-layer fix branch stays a proposal for Dan.
