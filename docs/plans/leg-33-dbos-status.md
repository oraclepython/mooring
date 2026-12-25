# Leg 33: DBOS status view — Implementation Plan

> **For agentic workers:** Mooring: sonnet subagents, briefs per skill `mooring-brief`.

**Progress:** approved by Dan, 2026-12-25 ("looks, proceed"); done 2026-12-25 (PR #275, ns10 b9cad95); results in the [notes §3](../design/leg-33-dbos-status.md#3-results-2026-12-25). Merge and ns10 upgrade under Dan's standing approval of 2026-12-18.

**Goal:** see from Mooring whether DBOS has anything open or left over.

**Spec:** the rulings in the [notes](../design/leg-33-dbos-status.md). Briefs and ledger: `.superpowers/sdd/leg-33-dbos-status/`. Branch `leg/33-dbos-status`, one PR, one ns10 upgrade.

| # | Task | Contents | Tests |
| --- | --- | --- | --- |
| 1 | `internal/durable`, `internal/api`, `cmd/mooring-api` | `Runner.Open`, the comparison, `GET /v1/engine`, the check after the start, OpenAPI, `docs/uri-reference.md` | each problem; each limit of 1 minute; the second comparison; DBOS unreadable; no secret or error text |
| 2 | `web` | the panel on Operations > Activity | nothing open, open work, problems, unreadable, refresh on an event |
| 3 | `deploy/e2e` | a leftover written into the database of a stopped API | the API names it; clean before and after |
| 4 | Finish | review, full gate, all end-to-end tests, PR, merge, upgrade test, ns10, records | |
