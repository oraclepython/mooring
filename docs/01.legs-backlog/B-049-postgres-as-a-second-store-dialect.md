# B-049: Postgres as a second store dialect

- **Status:** parked
- **Area:** Deploy and ops
- **Timeline group:** Parked by Dan
- **Source:** leg-06a §1.1; code review of the store, 2026-12-23

The single place for everything known about running Mooring on Postgres (Dan,
2026-12-23). Add new findings here.

## Summary

Possible, and ent is not the obstacle: ent 0.14.6 supports Postgres, and the
schema and nearly all queries carry over. The code around ent is SQLite-only,
so it is a piece of work, not a setting. The findings come from reading the
code at `2c05772`; **nothing has been run against Postgres yet**.

## Decisions (Dan, 2026-12-23)

1. **Why:** a more solid database option for the project, as is pretty much
   standard for open-source projects.
2. **SQLite stays, at 1-to-1 parity with Postgres.** Both are supported ways
   to deploy Mooring.
3. **ns10 does not move.** It stays on SQLite.

What follows from them (Claude):

- Every feature, schema change and migration ships for both databases, and the
  gate runs the store tests on both. A feature that works on only one is a bug.
- The database is chosen at install time by configuration. SQLite needs no new
  setting, so ns10 upgrades without a change.
- No SQLite-to-Postgres data copy is needed for ns10. A general conversion tool
  for other users would be a separate item.
- Several API instances are not a goal here.

## What already helps

- The API uses the `store.Store` interface and never sees ent types.
- Data reads and writes go through the ent client: no triggers, no raw-SQL
  writes, no logic in the database (leg-06a §1.2). Raw SQL is limited to
  opening the file, the migration runner and the history search predicate.
- The ent schemas set no SQLite-specific column types.
- Most IDs are UUIDv7 text minted by Mooring, not by the database.

## What needs work

1. **Opening the store** (`internal/store/sqlite.go`, `Open`, `enableWAL`,
   `pragmas`). It takes a data directory and hardcodes the driver, dialect,
   file name and pragmas. Needs a Postgres driver (`pgx`, pure Go, so the
   static build stays cgo-free), a dialect choice and a DSN setting. The DSN
   holds a password: treat it as a secret, never in git, logs or output.
   `cmd/mooring-api` calls `store.Open` in several places (serve, the CLI
   commands, `dnsprobe`), and `openStore` returns `*store.SQLite`.
2. **Transactions: the riskiest part.** `_txlock=immediate` lets only one
   write transaction run at a time, and the read-then-write code relies on it.
   Postgres defaults to `READ COMMITTED`, where two writers can both pass the
   same check. Example: `Commit` checks the expected head, counts
   `draft_changes` to get the next `seq`, then moves the head; the unique
   `seq` stops some races, not all. Options:
   - an advisory lock taken at the start of every `s.tx`: closest to today's
     behaviour and the smallest change (suggested starting point);
   - row locks (`SELECT … FOR UPDATE`) per transaction;
   - `SERIALIZABLE` with retries, which needs every `tx` body to be
     repeatable.
3. **Migrations** (`internal/store/migrations/`). All 19 files are SQLite SQL
   (backticks, `AUTOINCREMENT`, `PRAGMA`, table rebuilds). Postgres needs its
   own directory; it can start from one baseline file of the current schema.
   After that, every schema change needs a migration for each dialect, and a
   test that both end at the same ent schema.
4. **Migration runner and generator** (`internal/store/migrate.go`,
   `internal/store/gen/main.go`). The runner uses `strftime` and `?`
   placeholders, and relies on the write lock when two processes open the
   store at once. The generator replays on in-memory SQLite only; for Postgres
   it needs an empty Postgres database to replay on.
5. **History search** (`internal/store/history.go`, `historyContains`). It
   runs `lower()` on the JSON `ips` column. ent makes JSON fields `jsonb` on
   Postgres, and `lower(jsonb)` does not exist: cast to text. `jsonb` text
   also has a space after each comma, so recheck the B-151 rule on JSON
   punctuation.
6. **Value differences to check.**
   - `jsonb` keeps neither key order nor whitespace. Check anything that
     compares or hashes raw JSON (`detail`, `diff`, `before`, `after`). The
     revision `model` is a text column and lease `statements` are bytes, so
     both stay byte-exact.
   - Times become `timestamptz`, stored to the microsecond. Check cursors and
     tests that compare a Go time with the stored one.
   - Text ordering follows the database collation; SQLite orders by bytes.
7. **Tests.** The store tests must run against both dialects, with a pinned
   Postgres container. Several tests open `mooring.db` directly or use
   SQLite-only SQL (`group_concat`, `?`) in `internal/store`, `internal/api`
   and `internal/draft`. `scripts/gate.sh` needs a Postgres step.
8. **Deployment.** A documented Postgres option beside the SQLite one: Compose
   service or external server, credentials, startup order, backup and restore,
   supported Postgres versions, and what Mooring does when the database is
   unreachable (with SQLite that case hardly exists).

## Not solved by Postgres

- **Several API instances.** `serve` takes a lock on `serve.lock` in the data
  directory, which protects one directory on one host only. Hooks such as
  `OnDraftChange` are in-process, so other instances would not see them.
- **Clustering** is [B-050](B-050-clustering-replication.md): an
  application-layer protocol, not a database feature (Dan, leg-06a §1.1).
- The data directory stays: the TLS certificate and `serve.lock` live there.

## Suggested order

1. Dialect choice in `Open`, DSN setting, baseline migration, runner and
   generator.
2. Transaction locking, with concurrency tests on both dialects.
3. History search, JSON, time and ordering differences; store tests green on
   both.
4. Compose option, backup and restore, documentation for both databases.
