# Leg 17e: Export and clean-up — notes

Status: **planned 2026-12-18**, Dan's go of 2026-12-18 covers plan, build, merge and ns10 deploy.
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) §2 G12, G13; §4.5
(second set); §4.7 Export; §5 URLs; §6 row 17e.
Plan: [`../plans/leg-17e-export-cleanup.md`](../plans/leg-17e-export-cleanup.md).
Backlog: B-166. Branch `leg/17e-export-cleanup` from main a7c9603.

## 1. Scope

| Part | Backend | UI |
| --- | --- | --- |
| Export | `GET /v1/<list>/export?format=csv\|conf` with the list's filters | Export menu on list pages |
| Second set | leases debounce and safety net as Mooring options, handed to `mooring-leases` | Settings › Mooring › Drift & deploy gains them |
| URLs | — | Operations and Monitoring pages move under `/operations/*`, `/monitoring/*`; Comments under `/config/comments`; old URLs redirect |
| `/v1` | retired: `410 api_moved`; `mooring-leases`, healthcheck, `moor.sh`, docs on `/api/v1` | — |

Out of scope: B-171 (17b pages onto EntityPage) and the 17b–17c minors (B-169, B-172, B-173,
B-174) stay in the backlog.

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **Export lists.** Reservations, subnets, pools, shared networks, leases, classes, groups,
   keys, zones, failover peers, option definitions. Each list's own filter parameters apply
   (as `GET` of the list, no `limit`/`offset`: the whole filtered selection). Route
   `GET /v1/<list>/export?format=csv|conf` (`format` required; other values 400
   `invalid_value`). Leases export only `csv` (they are not configuration): `conf` → 400.
   (planner) Option definitions also export only `csv`: the renderer writes them as single
   statements without a `# mooring-id` marker, so there is no block to cut out; `conf` → 400
   `invalid_value` "option definitions export as csv only". (planner) The export runs the
   list's own `GET` handler in-process (capture writer of 17d, `limit`/`offset`/`format`
   removed from the query), so filters, `view=deployed`, masking and order are exactly the
   list's; an invalid filter answers the list's own 400.
2. **CSV.** RFC 4180, header row, the columns of the list's table in the UI (the list
   item's scalar fields; lists joined with `; `), UTF-8,
   (planner: the columns are fixed by rule, not per list: every top-level key of the items whose
   value is a scalar or an array of scalars, union over all rows, `id` first, then the rest
   sorted by name; objects and arrays of objects are left out; null → empty; numbers as JSON
   text; `true`/`false`), `Content-Type: text/csv;
   charset=utf-8`, `Content-Disposition: attachment; filename="mooring-<list>-<UTC
   yyyymmddThhmmssZ>.csv"`. Fields starting with `=`, `+`, `-`, `@` are prefixed with `'`
   (spreadsheet formula injection).
3. **conf.** The selected entities rendered by Mooring's renderer from the **draft head** as
   they appear in the file (each block whole, with its `# mooring-id` marker), in file order,
   secrets masked as `GET /v1/export` masks them; first lines
   `# Mooring export of <list>, draft revision <id>, <UTC time>` and
   `# filter: <query string or "none">`. (planner) The revision is the one the list read:
   the draft head, or the base with `view=deployed`; the first line then says
   `deployed revision`. Rendering: `m.Masked()` then `render.Render` (as `global.go` does); a
   block is cut from its header line (with the comment lines directly above it) to its
   closing `}`, de-indented; a selected block inside an already-cut block (a pool when its
   subnet is also selected) is not repeated. `Content-Type: text/plain; charset=utf-8`, attachment
   `…​.conf`. A key's secret is always masked; the export is for reading, not for import.
4. **Second set: leases only.** `leases_debounce_ms` (100..60000, default 2000) and
   `leases_safety_net_seconds` (30..3600, default 300) join the Mooring options (store columns,
   section Drift & deploy, environment `MOORING_LEASES_DEBOUNCE_MS` / `_SAFETY_NET_S` read by
   the API as the initial value like the first set). They reach `mooring-leases` **in the
   answer to each `PUT /v1/leases`** (`settings: {debounce_ms, safety_net_seconds}`): the
   process pushes at start and on every change, so it learns a new value at its next push
   with no polling and no new token scope. Its own environment is the value until the first
   answer. The helper's timeout, ready settle and stop timeout **stay host-managed**: the
   helper is the privilege boundary and trusts only its own environment (design §4.5 had
   them in the second set; changed here).
   (planner) `mooring-leases` takes a value from the answer only when it lies in the range
   above (else WARN log, value kept); a changed safety net resets the ticker; it logs INFO
   `leases settings changed` with both values. The answer's `settings` is not part of the
   read-now result.
5. **URL moves.** `/draft/*` → `/operations/draft/*`, `/batch` → `/operations/batch`,
   `/deploy` → `/operations/deploy`, `/deployments[/<id>]` → `/operations/deployments[/<id>]`,
   `/drift` → `/operations/drift`; `/events` → `/monitoring/events`, `/dns` →
   `/monitoring/dns`, `/lifecycle` → `/monitoring/lifecycle`, `/history` →
   `/monitoring/history`, `/notifications` → `/monitoring/notifications`; `/comments` →
   `/config/comments`. Old URLs stay as redirect stubs (`+page.ts` with `redirect(307)` (planner:
   307 as every existing stub and its tests use, not 301), query
   kept) like 17a's; every internal link uses the new URL. The 17a–17b redirect stubs
   (`/subnets` …) stay: bookmarks.
6. **`/v1` retired.** A request whose path starts with `/v1` (not reached through the
   `/api` rewrite) answers `410` problem `api_moved` "the API moved to /api/v1 (leg 17e);
   use /api<path>" for every method, before authentication. Tests: `api.Config.LegacyV1`
   (env `MOORING_LEGACY_V1=1`, undocumented outside tests and the README's rollback note)
   keeps the alias; the Go test servers set it, so existing tests keep their `/v1` paths; new
   tests cover the 410 and the `/api/v1` paths. Moving to `/api/v1`: `mooring-leases`
   (`internal/leasewatch/push.go`), the API's own `healthcheck` subcommand (`healthPath`),
   `moor.sh` and `SKILL.md`, `deploy/README.md` and `deploy/e2e` (the `call` helper
   prefixes `/api`). The audit keeps recording the canonical `/v1/...` path.
   (planner) Against the code: `healthPath` stays `/v1/health` (it is the canonical route the
   rewrite produces); the caller to move is the `healthcheck` subcommand's URL in
   `cmd/mooring-api/main.go` (`"/v1/health"`, ~line 336). The test switch is an unexported
   `legacyV1Tests` set by a new `TestMain` in `internal/api`, because ~10 test files build
   `Config{}` directly; `cmd/mooring-api/main_test.go` moves to `/api/v1`.
   `testdata/postman/*.json` (`{{base}}/v1` → `{{base}}/api/v1`) and `web/e2e/*.ts` also move.
7. **Order on ns10.** All three images move together (the leases image must speak
   `/api/v1` once the API refuses `/v1`); compose unchanged.
   (planner) Before the deploy the controller checks whether ns10's `.env.leases` sets
   `MOORING_LEASES_DEBOUNCE_MS` / `_SAFETY_NET_S`; if so the same values go into the API's
   `.env` (else the API's defaults override them at the first push).

## 3. Open questions for Dan (answered by Claude's calls above)

- Ruling 4 (helper values stay host-managed).
- Ruling 6 (410 for `/v1`; Postman collections of Dan's need `/api` added).

## 4. Results

Built 2026-12-18 on Dan's go ("17d-17e, then 18b. Plan, implement, merge and deploy without asking"); planned by an opus subagent (Dan asked), built by sonnet subagents, verified by the controller. Merged as PR #98 (4f6769c) and deployed on ns10 2026-12-18 (backup data.bak-6bbd09a; migration 0017; ns10's compose.yml, still the pre-17a file, replaced by the repo's and kept as compose.yml.6bbd09a; `.env` sets none of the newly passed variables).

- Commits: 6d337f4 export, 20e2ac3 leases settings, 8fcf522 `/v1` retired (also `deploy/compose.yml` passes `MOORING_LEGACY_V1`), 27c512b URL moves, 59c1021 web export and leases fields, e2f1699 e2e, dc29446 review fixes.
- Review (sonnet): 0 critical, 1 important (compose did not pass the two leases variables to the API), 4 minor (CSV guard for TAB/CR and plain numbers, empty-selection header, conf revision read once, `format` filter in `exportHref`); all fixed in dc29446.
- e2e: all green except two failures that also fail on main a7c9603: #96 (helper mount check) and #97 (`stopped_and_hand_edit`), B-179.
- On ns10: leases settings 2000 ms / 300 s (defaults), a bare `/v1/health` answers 410.
- Note for later: `web/src/lib/listquery.ts` already failed `prettier --check` before this leg and was left alone.
- Dispatches: opus 1 (planner), sonnet 9 (6 tasks, review, fix wave, task 4/5 in worktrees). No fix rounds.
