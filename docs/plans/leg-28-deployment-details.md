# Leg 28: deployment details — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved by Dan 2026-12-24 with the marking inside a line, including the merge and the ns10 deployment; done 2026-12-24.

**Goal:** a deployment's page shows where it is, its whole `dhcpd.conf` and what differs, with Restore at the top.

**Architecture:** two read routes build masked texts on the server; the web gets one viewer component for a file and for a difference. No migration, no new dependency, dhcpd untouched.

**Spec:** [`2026-12-24-deployment-details-design.md`](../design/2026-12-24-deployment-details-design.md); rulings in the [notes](../design/leg-28-deployment-details.md).

One slice, one PR, one ns10 deployment. Briefs and ledger: `.superpowers/sdd/leg-28-deployment-details/`, written after approval.

## Global constraints

- No secret in an answer, log or error; no file path in an answer. Nothing here writes a file or a row.
- Backups are read only by Mooring's own name for that deployment (the check of `RemoveBackups`), regular files only.
- Times through `fmtTime`. Every value in the address is parsed and written again, never used as a link as it is.
- Tests first and seen red; the gate green; an `openapi.json` change commits `schema.d.ts`.

## Review focus

- The live file holds a secret that is in no revision, or does not parse: still masked (task 1).
- Retention removes the deployment while its page is open: the tabs say it was removed (task 3).
- A backup replaced by a link or a folder: refused, not followed (task 1).
- `from` in the address is hostile (`//evil`, a script, 10,000 characters): the path leads to the plain list (task 2).
- Switching quickly between older and newer: only the answer for the page shown is used (task 3).

## Tasks

- [x] **Task 1: file and difference in the API** (new `internal/api/deployment_file.go`; `internal/draft/diff.go`; `internal/deploy`; `openapi.json`)
  - Produces: `GET /v1/deployments/{id}/file` → `{text, exact}`; `GET /v1/deployments/{id}/diff?against=before|live` → `{against, lines: [{op: " "|"+"|"-", old?, new?, text}], added, removed, secret_changed, exact}`, every
    line of the file, so the web chooses what to fold; `draft.LineDiff(a, b string) []Line` split out of `unified`, which keeps its output; `(*Deployer).ReadBackup(dep)`.
  - `GET /v1/deployments/{id}` gains `older` and `newer` (ids, absent at the ends), in the order of the list.
  - Codes: 400 `invalid_against`; 404 unknown; 409 `no_backup` (with `record_only` told apart in the message); 503 when the live file cannot be read.
  - Tests: exact by rendering, by the next backup, and neither; before, live, equal files; a live file that does not parse; secrets of either file in no answer; only a secret differs; link, folder and foreign backup name refused;
    `unified` unchanged on its existing cases; neighbours at both ends and with equal `started`; 5,000 lines within a second.
- [x] **Task 2: the page's frame** (`operations/deployments/[id]/+page.ts` redirect, `[id]/[tab]/+page.svelte`, `ListPage.svelte`, `listquery.ts`)
  - Path with `from`, older/newer, title line with status and Restore, tabs Details, Changes, File; old addresses still work.
  - Tests: page 3 with a filter and size 50 comes back after a reload; without `from` the plain list; hostile `from`; Restore disabled with the reason per status, its confirm, 412, lost answer as today, and kept while switching tabs; the page of a removed deployment.
- [x] **Task 3: viewer** (new `web/src/lib/components/ConfView.svelte`, used by Changes and File)
  - Line numbers, search with count, next and previous, jump between changes, folding to 3 lines around a change, scrolls inside its window, keyboard reachable, colour never the only sign (`+` and `-` shown). In a pair of a removed and an added line the changed part is marked in a stronger shade.
  - Tests: the marked part (one word, the start, the end, a line without a partner, two lines with nothing in common: no mark), folding, whole file, both switches in the address, "No difference.", each message for a missing backup, the secret notice, not exact, a slow older answer dropped.
- [x] **Task 4: close:** guide, browser test (list page 2 → deployment → Changes → File → back to page 2; a restore from the title line), review, gate, all end-to-end tests, PR, merge, ns10 deployment, checkpoint.
  - ns10 after: healthy, no drift, dhcpd not restarted; for ten deployments the counts of the Changes tab equal a diff of the backups made on the server.
