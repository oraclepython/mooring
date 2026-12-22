# Leg 22: UI polish — notes

Status: **done 2026-12-22** (22a–22f on ns10, results in §9); planned 2026-12-21, on Dan's word of that day ("we need to finish any and all
related to UI polish"). Planner opus; implementers sonnet; plan reviewed the same day (§8).
Items: N8 (B-080 to B-087, B-094, B-097, B-107, B-108, B-122, B-180), N12 (B-168, B-169, B-171
to B-174) and the web parts of B-147 and B-148 (their other parts stay with leg 21). Plan:
[`../plans/leg-22-ui-polish.md`](../plans/leg-22-ui-polish.md).
Slices: **22a** five bug fixes, each on its own `fix/` branch; **22b** the last three entity pages
on the shared shell; **22c** serving, wording, grid, events; **22d** batch; **22e** API and Settings
minors; **22f** blocks editor. Each slice merges and deploys alone.
No compose, env or migration change in any slice.

## 1. Goal

A lost connection never leaves a stuck button or a silently dead page; what the API knows (nested
blocks, drift differences, failed loads) is shown; one entity-page shell serves every page; a key
and the zone that uses it go into one batch without the secret touching localStorage; blocks can be
edited in the UI.

## 2. Scope and verified state (main f14c452; read in the code, not run)

| Item | Today | Disposition | Task |
| --- | --- | --- | --- |
| B-080 | `internal/webui/webui.go:42` CSP has no `style-src`; the kit's announcer has a static style (`@sveltejs/kit/src/runtime/components/root.svelte:50`); `web/e2e/helpers.ts:24` ignores the message | planned | 12 |
| B-081 | `internal/api/deployments.go:140` sets Title to the code; `DeployResult.svelte` never reads `semantic_diff`. `live_mismatch` itself no longer exists | planned | 14, 15 |
| B-082 | `webui.go:50-66`: any missing path answers the index with 200; assets get no `Cache-Control` | planned | 12 |
| B-083 | per-endpoint tests only (`internal/api/openapi_test.go`) | planned | 19a, 19b |
| B-084 | `scripts/gate.sh` web step: `git diff --exit-code` after `gen:api` | planned (ruling 9) | 13 |
| B-085 key | The `paths.ts` mirror is **already gone** (entity ids, leg 13; `web/src/lib/api/paths.ts` has only `idPath` and `entityRoute`). Left: `replace('/', '_')` in `routes/network/pools/new/+page.svelte:27,32` and `pools/[id]/[tab]/+page.svelte` (`subnetLabel`) | planned (residual) | 16 |
| B-085 e2e | `web/e2e/reservations.spec.ts` sets a value a reused stack already has | planned | 16 |
| B-086, B-097 | `KeyForm.svelte:86-94` refuses to queue a typed secret; a queued key create carries none | planned | 20, 21 |
| B-087 | findings carry no step (`internal/api/problem.go:26`) | planned | 22, 23 |
| B-094 | typed calls send `%3D` | planned | 11 |
| B-107 | no scroll (`LeasesView.svelte:49`); `.state-reserved` uses `--ok-bg` (`AddressGrid.svelte:148`); a larger subnet shows one line of text | planned | 17 |
| B-108 | `reservations/new/+page.svelte:83-87,134` re-keys the form | **bug** | 5 |
| B-122 load guard | **already fixed**: `RangesPanel.svelte:26-52` (`gen`), test "overlapping loads answered out of order keep the newer data and etag" | done | – |
| B-122 thrown Stage | `web/src/lib/stage.ts:46` has no catch; every caller stays busy | **bug** | 1 |
| B-147 web | `drift.ts:77` no guard or catch; `events.ts:25` `loaded` never cleared; `RangesPanel.svelte:29` unmounts the table; events page Reload applies the form; `gapNotice` misplaced (`events.ts:17-22`); gap check by time (`:120`) | planned | 18 |
| B-147 DDNS band | counts live events only (`events.ts:133`) | **bug** | 4 |
| B-147 "restart audited as a deployment" | backend | leg 21 | – |
| B-148 web | `RangesPanel.test.ts` mocks `onDrift`; no reload-after-filter-change test | planned | 18 |
| B-148 Go and e2e cleanup | backend | leg 21 | – |
| B-168 | API complete; `BlocksView.svelte` read-only | planned | 28–30 |
| B-169 | table below | planned / accepted | 9–11, 24 |
| B-171 | reservation, subnet, pool pages carry their own plumbing | planned | 6–10 |
| B-172 | table below | planned | 6, 7, 11 |
| B-173, B-174 | table below | planned / accepted / open | 13, 24–27 |
| B-180 | `drift.ts:117-126` drops the stream and says nothing | **bug** | 3 |
| new | `BlocksView.svelte:27,32` print only items with `text`: a nested block is **silently missing** | **bug** | 2 |
| new | on the reservation page Confirm sits inside the hidden General part while Delete… is in the header: on another tab a click shows nothing | fixed by the move | 7, 10 |
| new | `AddressGrid.svelte:51` Read leases now stays disabled after a thrown fetch | with B-122 | 1 |
| new | the batch table numbers steps from 0, every message from 1 | planned | 23 |

Minors of B-169, B-172, B-173 and B-174, one by one:

| Minor | Disposition |
| --- | --- |
| 169 options with no effect are dropped from the catalogue | task 24: list them, marked |
| 169 `q` ignored on comments, watches, deployments, revisions | task 24 |
| 169 subnet `usage` counts apart from the grid; overlapping ranges twice | task 24 (ruling 20) |
| 169 `infinite` offered for `ddns-ttl`, `ping-timeout`, `ping-cltt-secs` | task 24: type only, grammar unchanged (ruling 21) |
| 169 `ping-timeout-ms` grammar not checked against `stables.c` | **already right**: server row 100 has format `T` (`internal/conf/catalogue/options_table.go:282`), the lease-time grammar |
| 169 write answer on every tab | tasks 8–10 (pages), 11 (Global) |
| 169 text values carry dhcpd's quotes | accepted (ruling 22) |
| 172 answer stamped at the end; write after an id change; raw id in links; blank tab without scope | task 6 |
| 172 `NewEntity` cast; class link twice; "Create in draft" on a lone peer or shared network | task 11 |
| 172 test gaps on the shell | tasks 6, 7, 11 |
| 173 stale notes, racing loads, items in Other while the catalogue loads | task 26 |
| 173 unknown permit gets N8; one target's error fails `/v1/impact`; test gaps | task 25 |
| 173 `/drift` keeps its list after Reconcile | task 27 |
| 173 lifecycle filter hides draft-only hosts; a read error fails the list | accepted (ruling 23) |
| 173 `last_change` accepted and ignored in requests | accepted (ruling 23) |
| 173 provenance ordinals and the 1000-entry limit | **stays open** (§5) |
| 173 `Chain`/`Effective` rebuild the index per target | **stays open** (§5) |
| 173 verbatim words shown unredacted | **stays open** (§5) |
| 174 poll seconds lost when the poll is off; settings test gaps | task 25 |
| 174 `staleFinding`'s caller not tested | **already covered**: the one caller is `internal/api/leases.go:403`, tested by `TestLeasesStale` (`leasesgrid_test.go:125`) |
| 174 Leases list formats `ends` at load | task 27 |
| 174 gate and `schema.d.ts` | task 13 |
| 174 `RunAudit` registers a hook per call | accepted (ruling 23) |

## 3. Rulings (Claude's calls, open to Dan's correction)

**22-1. What is a bug here:** the user loses typed input, gets stuck, or is not told that something
failed or is missing. That gives five (tasks 1–5), each with an issue and a `fix/<n>-<slug>` branch
from the latest main. Everything else is polish on leg branches. Cost if wrong: one more issue and PR.

**22-2. A request without an answer is a problem with status 0.** A helper `answered()` in `client.ts`
turns a thrown fetch into the usual `{response, error}`. The global fetch wrapper keeps throwing: the
deploy page depends on it to show "may or may not have run". Why: one place, and the deploy page's lock
stays. Cost if wrong: a call site is missed and behaves as today.

**22-3. The event stream reconnects by itself, bounded.** When the browser has given up and the session is
alive, retry after 5, 15, 30, 60 and 120 s, then stop and say so, with a Reconnect button; the browser's
`online` event also retries. It is a reconnect of the one event stream, not polling: no data is read on a
timer, and it ends after five tries. The count restarts only after a stream stayed open 60 s, so a server
that accepts and drops cannot cause an endless loop. The band appears once an interruption has lasted
10 s. Cost if wrong: change one list of numbers.

**22-4. DDNS failures missed while disconnected are read back once per reconnect.** The first open takes
a baseline of known failure ids without counting them; each later open counts unknown ones. It reads one
page (100), so a longer outage under-counts. If the baseline read fails, the next one becomes the
baseline. Cost if wrong: a band count too low; the Events page has all of them.

**22-5. Picking another address changes only the address field** (B-108): an effect inside the form
writes `fixed`, nothing re-mounts. A fixed address typed by hand is replaced by the pick, which is what a
pick means.

**22-6. The shell comes before any other work on those pages** (B-171 first), because B-172's guards, the
blocks editor and the write-answer rule would otherwise be built four times.

**22-7. A write finished after the user left.** The write is still sent (the user clicked). Its answer
never touches another entity; a failure is shown as "The change to X was not saved" on the page now open.
An answer belongs to the tab it was started on: it waits there and clears when that tab is left.

**22-8. CSP: allow exactly the kit's announcer style**, `style-src 'self' 'unsafe-hashes' '<hash>'`; a
web test compares the kit's source with the constant so an upgrade cannot drift unseen. `unsafe-hashes`
covers only that one string. Cost if wrong: remove one directive; the message returns.

**22-9. The gate compares `schema.d.ts` with itself before and after `gen:api`**, not with HEAD: a
comparison with HEAD would still fail on a correct, uncommitted regeneration, which is the complaint.

**22-10. 404 for missing assets, index for app routes.** 404 for anything under `_app/` and for a single
path segment with an extension (`/favicon.ico`). Everything else keeps the index, since old
bookmarks such as `/subnets/192.0.2.0_24` contain dots. `_app/immutable/*` is cached for a year; a 404 is `no-store`.

**22-11. Deployment problems get a title in words; the code stays in `errors[].code`.** The text comes
from the backend. Cost if wrong: a script comparing `title` with a code breaks; none is in the repo, and
the code has always been in `errors[].code`.

**22-12. Key secrets in the batch live in memory only** (B-086, B-097). A queued key step is stored
without its secret plus a random `secretRef`; the secret sits in a module-level `Map` in that tab and is
added only to the request. After a reload, in another tab, after logout or when the session ends (a 401 on any call included) it is
gone: the step then says "secret not kept" and Test, Stage and further Add to batch are refused until it
is typed again or the step removed. References are random (not counters), so an old step can never pick
up a newer secret. Persisting strips a `secret` again as a second line of defence.

**22-13. Findings of a batch name their step** (B-087): `step`, 0-based like `index`, on findings of
`POST /v1/draft/batch` answers and refusals. The server replays the batch step by step and analyses after
each; the step is the first from which the finding is present until the end. Findings that were there
before the batch get none. Above 200 steps, or when the replay takes over 3 s, no attribution is made and the page
shows them on top as today; findings that all stood before the batch need no replay. Cost if wrong: a finding points at a contributing step rather than the "guilty" one.

**22-14. Step numbers are 1-based wherever a person reads them;** the API index stays 0-based.

**22-15. `key` in the Subnet answer is read-only**, refused with the existing read-only error when sent, exactly
as Pool does.

**22-16. No summary grid for large subnets:** the panel shows the usage counts the API already gives. A
drawn summary would be a feature of its own.

**22-17. The schema test is a small validator in the test package** (no new dependency) that also fails on
a property the schema does not name. Gaps it finds are fixed in `openapi.json`, never by changing an answer.

**22-18. Blocks are edited as text** (B-168): expressions and body lines are sent as `{"text": …}` and the
API parses them; nested blocks keep their id. No expression builder: that would put grammar in the client.

**22-19. Blocks editor last:** it is the only feature here and builds on tasks 2, 7 and 20.

**22-20. Usage counts distinct pool addresses**, and shares the range arithmetic. A subnet with
overlapping ranges shows a smaller, correct number.

**22-21. `infinite` stays accepted in files** (dhcpd reads it); only the UI's hint for those three goes.

**22-22. Text values keep dhcpd's quotes.** The value shown is the token in the file and round-trips
unchanged; stripping quotes would change the API's request and answer. Closed as intended.

**22-23. Closed as intended:** a host only in the draft has no lifecycle state, so a state filter leaves
it out; a lifecycle read error fails a list filtered by lifecycle, since a silent partial list would be
worse; `last_change` in a request is ignored so an answer can be sent back; `RunAudit` has one caller.

## 4. Dan's decisions (2026-12-21)

1. **Key secrets may stay in the browser tab's memory while a batch is open: yes** ("yes, keep the key in
   browser's tab memory"). Ruling 22-12 stands; tasks 20 and 21 are built.
2. **The blocks editor (B-168) is part of this leg**, as 22f, last ("22a through 22f").
3. Go for the whole leg: PRs, merges and deploys without asking; Dan is told after each slice.

## 5. Proposed to stay open

- **Provenance of global items** (B-173: `#n` can shift, 1000-entry limit). Options and parameters have no
  ids, so a sound fix gives them ids in the model: a data change, not polish. Effect today: a "set by
  hand" mark can sit on the neighbouring item of the same name.
- **`semantic.Chain`/`Effective` rebuild the index per target** (B-173). Speed only; no slow `/v1/impact`
  has been reported and none was measured here. Reopen with a measurement.
- **Verbatim words unredacted** (B-173). A security question about statements Mooring does not know, in
  `GET /v1/global` as well; it needs a masking rule in `internal/conf/model`, not UI work. Move it to a
  backend group.

## 6. Bugs: proposed issues (controller creates them; example values only)

**1 — "A lost connection leaves Stage and Add to batch stuck without a message"** (B-122)
> When the network fails while a step is checked or a change is applied, the request throws, nothing
> catches it, and the button stays at "Checking…" or disabled until a reload. Expected: a message, and the
> button usable again. Steps: open a subnet's Address map, go offline, click Stage on a range.

**2 — "The Blocks tab hides nested blocks"**
> A block inside another block is left out without a trace. Example:
> `if option vendor-class-identifier = "x" { if known { default-lease-time 60; } }` shows an empty `if`.
> Expected: the nested block with its contents.

**3 — "Live updates stop for good after a server error"** (B-180)
> When `/api/v1/events` answers 500 or 503 once and the session is valid, the page never reconnects and
> does not say so; drift, events and deployment progress stay frozen until a reload. Expected: bounded
> retries, a visible band, a Reconnect button.

**4 — "DNS update failures during a reconnect never reach the band"** (B-147)
> The "DNS update failed" band counts only events received live. A `ddns-failure` stored while the stream
> was down appears on the Events page but not in the band.

**5 — "Reserve device: picking another address loses typed fields"** (B-108)
> On `/network/reservations/new?lease=…`, typing a client ID and then choosing another address clears it
> (all fields but name and MAC). Expected: only the address changes.

## 7. Deploy

22a, 22b and 22d (except task 22) change only the embedded web UI; 22c and 22e also the API. All ship in
the `mooring-api` image: a normal upgrade per `deploy/README.md`, no new step, variable or migration.
After 22c, check once that an old open tab reloads cleanly: missing assets now answer 404.

## 8. Plan review (2026-12-21, opus)

No ruling was reversed. All five bugs were confirmed in the code. Substantive changes to the briefs:

- **Task 20, session end:** a 401 on an ordinary API call closes the stream, so `onSessionEnded` never runs and the
  secrets would have stayed in memory. They are now also forgotten when `sessionExpired` turns true.
- **Task 20, two lost secrets:** each repair was refused because of the other lost step, so neither could be repaired.
  Typing a lost secret into an otherwise unchanged step now replaces it without the check; Test checks the batch.
- **Task 22, replay cost:** measured with a throwaway benchmark (core and ns10 checks, the anonymised ns10 file, about 70
  hosts, development laptop): 38 ms per analysis, so about 8 s for 200 steps; 1.3 s per analysis with 1000 hosts more,
  which would pass the server's one-minute write limit after the batch is already stored. Added: no replay when every
  finding stood before, and a 3 s budget. The last-cause test is written out (the old shape set one field twice).
- **Task 23:** a finding in a row shows its subject; the message is a fixed text that names no entity.
- **Task 19** is split into 19a (checker, now with `const`) and 19b (answers and spec gaps).
- **Task 1:** the Test draft page was missing; it hung at "Running dhcpd -t…" the same way.
- **Task 4:** `syncDdns` takes an answer without `items`; the existing stream tests' stubs would have made it throw.
- **Task 3:** `reconnect` starts the band's 10 s again. **Task 6:** the harness gets the Reload button its test needs.
- **Task 12:** `web/src/csp.test.ts` exists; the new test is appended, not a new file.
- **Tasks 11, 17, 25:** class id as fallback label; one scroll snippet, and no "may have ended" while loading; `*e.ID`.
- **Order:** 17 needs 22b (`SubnetMap`), 15 needs 22a (`answered`), 26 needs 25.

Controller, after the review: both additions are accepted (the 3 s budget is part of ruling 22-13, the repair of
one lost secret while another is lost part of 22-12). Logging out without a connection also fails silently
(`Header.svelte` `doLogout`); it joins task 1, the same bug. Tests run with `GOFLAGS=-timeout=40m`, since
`internal/api` alone took 509 s on a busy laptop (Go's default limit is 600 s); `gate.sh` stays as it is.

## 9. Results

**22a (2026-12-21, main and ns10 f98665b).** Issues #122–#126 (PRs #127–#131). The slice review (sonnet) found nothing
critical and three gaps, fixed before the deploy: #132 (PR #134) and #133 (PR #135).
- **Ruling 22-24 (extends 22-2):** a GET that gets no answer is an answer of status 0 for every caller, decided in the
  `client.ts` wrapper; writes keep throwing. The first session check has three results: only a 401 leads to the login
  page; no answer or a 5xx shows "Mooring does not answer" with Try again. Cost if wrong: one line.
- Verified: gate green; full e2e green on the five fixes, web e2e again on all seven; in Chromium: offline Add to batch
  and log out, a refused stream that recovers, a nested block. ns10: healthy, drift false, dhcpd not restarted.
- Carried: a nested block whose contents alone change stays as first read while the page is open (22f); `refreshDrift`
  has no guard (task 18); `/v1/impact` and deploy-page read failures (tasks 26, 15).

**22b (2026-12-21, main and ns10 524391b, PR #137).** Tasks 6–11 as planned; the three old pages lost no behaviour (each compared
with its old version). The slice review (sonnet) found nothing critical; two important and four minor findings fixed in 11b.
- **Ruling 22-25:** a list whose read failed says "Could not be read." and never "none". Cost if wrong: one string.
- **Ruling 22-26:** a failed load shows above every tab of an entity page, not only on General; a later success clears it.
- A queued subnet is shown as written (`198.51.100.0/24`), no longer with `_`. The review's wish to restore the old form was refused.
- From the screenshots: spacing in the breadcrumb and title, and the button that queues a delete reads "Add delete to batch".
- Verified: gate green on the last commit; full e2e green before 11b, web e2e again after it; in Chromium every tab of the three
  pages, Delete… from Leases, creates that are only in the batch, a failed load on Options, focus and Escape in the dialog.
  ns10: healthy, drift false, 70 leases pushed, dhcpd not restarted.

**22e (2026-12-21, main and ns10 6dbbd20, PR #143).** Tasks 24–27 as planned. The slice review (sonnet) found nothing critical; its four
important points were tests that could not fail (audit interval reset, `?q=` paging, the drift page's busy guard, impact redaction) and
eight minor ones; all but one note are fixed in 27b, so no backlog entry.
- **Ruling 22-31:** `TestImpactRedaction` stays as a guard: the draft the impact handler reads already holds key secrets masked, so no
  mutation of the notes can reveal one. Cost if wrong: one test.
- **Ruling 22-32:** after a successful Reconcile whose re-read fails, the drift page drops the old differences (the alert says why); a
  catalogue read that succeeds on Try again re-mounts the editors, so items move to their sections. List pages reload only when the page
  size changes, not on any other setting.
- B-173's three open points (§5) move to the backend group N9.
- Verified: gate green on the final code; Go e2e (40 tests) green on the final backend, the browser suite (16 specs) and the ranges panel
  on the final commit. ns10: healthy, drift false, dhcpd loaded, 70 leases pushed, `GET /v1/impact` answers `skipped` 0, no WARN/ERROR.
- Known limit of 22-7: a write that fails after the user went to a page without the shell (a list, Overview) is not reported there.

**22c (2026-12-21, main and ns10 5c4c077, PR #139).** Tasks 12–19b as planned. The slice review (sonnet) found nothing critical or
important; five of its eight minor findings are fixed in 19c.
- **Ruling 22-27:** two deployment titles differ from the brief, because the short form hid what happened to dhcpd: `restore_failed`
  is "The deployment failed and the previous file could not be restored", `draft_unreadable` "The restore was applied, but the
  draft could not be read". A failed validation says "The validation could not run". Cost if wrong: three strings.
- Spec gaps the new test found, all corrected in `openapi.json`, no answer changed: the 13 entity deletes (`DeleteResult`),
  `GET /v1/revisions/{id}` (`RevisionDetail`), `comments` of global, `subnet_label` of a profile subnet. What it does not see: B-183.
- Verified: gate green on the last commit; full e2e green before 19c, web e2e again after it, `reservations.spec` twice on one
  stack; in Chromium: no CSP message, 404 for missing assets, all hashed assets from the cache on the second load, a `/21`
  subnet, the grid in dark mode. ns10: healthy, drift false, 70 leases pushed, dhcpd not restarted.
- At the start the API logs one warning when its first nudge comes before the leases service has its socket; the service reads by itself.

**22d (2026-12-21, main and ns10 322adbf, PR #141).** Tasks 20–23 as planned. The slice review (sonnet) found nothing critical, one
important and six minor points; the important one and two minor ones are fixed in 23b, two are in B-184.
- **Ruling 22-28:** a finding is recognised by its `ID` with host renames applied, as the pipeline does, not by check, path and
  message (task 22's brief): otherwise renaming a host gave its standing warning a step. Cost if wrong: one function.
- **Ruling 22-29:** when a batch's findings get no step although it was tried, the API logs the reason (`too_many_steps`,
  `time_budget`, `replay_failed`), never a finding or a name. Cost if wrong: one log line.
- **Ruling 22-30:** a check that ends after the session did queues its step without the secret (marked as lost). The text of an open
  form stays under the login overlay, as before.
- Verified: gate green on the final code; 41 e2e tests green before 23b, the browser suite (17 specs) on the final commit; in
  Chromium: the secret in no storage and not in the page, marks for held and lost, a lost secret typed again, a duplicate MAC in its row.
  ns10: healthy, drift false, 70 leases pushed, dhcpd not restarted.

**22f (2026-12-22, main and ns10 1bb209c, PR #145).** Tasks 28–30 as planned, the blocks editor (B-168); web only. The slice review (sonnet)
found nothing critical, one important and seven minor points; all are fixed in 30b, with what the first browser run and its screenshots showed.
- **Ruling 22-33:** a block write uses the ETag of the read its form was filled from; if the draft moved meanwhile it is refused (412) and
  Reload is offered. Cost if wrong: one argument.
- **Ruling 22-34:** a changed list of branches is sent whole and in full, never as a partial change. Cost if wrong: one function.
- **Ruling 22-35:** one block form is open at a time; after a write the whole list, nested blocks included, is read again (closes the
  point carried from 22a). Cost if wrong: more forms, each with its own ETag.
- **Ruling 22-36:** steps on a block stand under that block on the Batch page, not under "Global and comments". Cost if wrong: one rule.
- **Ruling 22-37:** a queued nested block names its branch by position. The page refuses a change that would move or remove that branch and
  names the step; it does not rewrite the other step. Cost if wrong: one extra step for the user in a rare case.
- Also fixed: statements of a block ran together on one line (a global `.body` rule); a group or failover peer that is only in the batch
  now shows its name as title.
- Known limits: steps moved on the Batch page, or a draft changed by somebody else before staging, can still re-aim a queued nested block
  (Test batch shows the result); blocks with the same header have buttons with the same names.
- Left over: B-185 (minors), among them the first of these limits.
- Verified: gate green on the final commit; Go e2e (40 of 41, the ranges panel passed when run alone) on 07cce68, no Go change after it; browser
  suite (18 passed) and ranges panel on the final commit; in Chromium: a switch with case and default, a nested block, a refused
  condition, a queued block, dark mode and a narrow window. ns10: healthy, drift false, dhcpd loaded and not restarted, 70 leases pushed.
  The one WARN after the start is the known leases nudge before the socket exists (22c).

**Leg 22 is done** (22a–22f). Leg 21 resumes with 21c, task 8, on `leg/21c-event-edges`.
