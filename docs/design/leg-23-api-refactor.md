# Leg 23: API refactor — notes

Status: **done 2026-12-22**, on ns10 at 4fe522a. Dan, 2026-12-22: "start N6, including fixing the bugs." 23a (the three bug fixes) went ahead on
that; Dan approved the [plan](../plans/leg-23-api-refactor.md) for 23b and 23c, with the merges and the deploy, the same day.
Item: N6 (B-095, B-106, B-115, B-118, B-119, B-120).

## 1. Scope

- **23a, bugs:** Stage (`POST /v1/draft/batch/check`) refuses what the batch test would refuse (B-118, B-119, B-120).
- **23b, structure:** one listen helper (B-106), a batch body decoded once and names refused everywhere (B-115), `blocks.go` split.
- **23c, tests:** the API tests send ids themselves; the test fixture no longer translates names (B-095).

Out of scope: any behaviour change in 23b and 23c, new endpoints, the web.

## 2. Findings (main cbf345e)

- **Translation.** `fixture.do` rewrites a request's path or body when it holds a name. Measured by logging every call of the whole
  `internal/api` test run: 5,127 calls, 549 translated (424 paths, 159 bodies), from 357 source lines in 130 tests of 27
  files. The backlog's "about 230 tests" is out of date. Most lines: classes 48, reservations 35, optdefs 29, keys 26, subnets 23, views 22,
  sharednets 21, groups 20.
- **Names on write routes.** A throwaway test sent an existing entity's name to every write route with an id in its path (64), alone
  and as a batch operation: none accepted it. 52 answered 400 `invalid_id`, comment and block ids 404. Not proven: the eight
  `POST …/blocks` routes, which refused the test's body first.
- **`opEntity`** answers "" (the global scope) for a name path; the drift gate then compares the wrong entity, but the
  operation itself is refused, so nothing gets through.
- **Batch body.** `handleBatch` decodes it in `planBatch` and again for the drift gate; Stage encodes its operations back to JSON so that
  `planBatch` can decode them; `attributeFindings` decodes a third time. Planning afresh there is needed (an edit runs once), decoding is not.
- **`listen()`** is the same code in `cmd/mooring-helper` and `cmd/mooring-leases` but for a comment; only the helper's copy has a test.
- **`blocks.go`** has 1,899 lines: routes, request parsing, the builder, reference checks, writes and views.

## 3. Decisions (Claude's calls, open to Dan's correction)

1. **Bugs first, one issue and branch each** (Dan's bug rule): #152 (B-119), #153 (B-118), #154 (B-120), stacked because all
   three change `handleStage`.
2. **Order in Stage:** If-Match, then the request, planning, ids of the base, edits up to the staged step, that step's own ranges,
   the later edits, the drift gate. Accepted: with a drift overlap **and** a taken id the batch test names the overlap and Stage the
   id; both refuse.
3. **`internal/unixsock`** holds the one `Listen(path)`; the helper's test moves there.
4. **`planBatch` takes decoded operations.** One `decodeBatch` for the body; Stage passes its operations directly.
5. **A permanent test** sends a name to every write route, alone and in a batch, with a body the route takes, and wants a 4xx. If
   a route accepts one, that is a bug with its own issue and branch, not part of the refactor. `opEntity` keeps its code; its comment
   says why a name is harmless.
6. **`blocks.go` is only moved, not rewritten:** `blocks.go` (documentation, routes, scopes), `blocks_find.go` (lookups in the model),
   `blocks_parse.go` (request), `blocks_build.go` (builder), `blocks_refs.go` (define callers, unbound reads), `blocks_write.go`
   (POST, PATCH, DELETE), `blocks_view.go` (views and GET handlers). Proof: the declarations before and after are the same text.
7. **Tests name entities through a strict lookup:** the existing `idOf(t, f, "subnet:192.0.2.0_24")`, which fails the test for an
   unknown name. No assertion changes; a test that needs one stops the task.
8. **Shrinking list:** while files move, a translation in a file that is already done fails its test. At the end the list, the
   translation code and `byID` go, and `do` sends exactly what the test wrote.

## 4. Progress

See the [plan](../plans/leg-23-api-refactor.md).

## 5. Results

**23a** (task 1; 956026a, 508b8ec, af5b5a8; PRs #155, #156, #157, merged and deployed 2026-12-22): Stage compares the ETag first, runs the
base-id check of the batch, and runs every step. Built by one sonnet agent, no fix round; full diff read by the controller, no separate review.
Gate and full e2e green at af5b5a8. ns10: healthy, drift false, gate open, no WARN or ERROR, dhcpd not restarted.

**23b** (tasks 2 to 4; d0424ad, cb70ddd, 5664160, a13694c, 3773420; PR #161, merged and deployed 2026-12-22): `internal/unixsock.Listen`
replaces both copies; the batch body is decoded once and `planBatch` takes the operations; `TestWriteRoutesRefuseNames` sends a name to every
write route with an entity in its path, alone and in a batch, and wants `invalid_id` (404 for blocks and comments, whose ids are looked up);
no route accepts one. `blocks.go` (1,899 lines) is seven files, moved only: every line is the same before and after. One review, one fix round
(the names test accepted a 404 that 14 DELETE routes give for a real id too). Gate and full e2e green at a13694c; the last commit is test only.
ns10: healthy, drift false, gate open, no WARN or ERROR, 70 leases pushed, dhcpd not restarted.

**23c** (tasks 5 to 7; 31be5db to 7b5920f; PR #163, merged 2026-12-22; tests only, nothing to deploy): every request in the API tests names
its entity as `{kind:key}`, resolved by `f.at`; the translation, `byID` and the shrinking list are gone. Expected results on the changed
lines are the same; dumps of all requests differ by 11 removed duplicates. Two weaknesses found on the way and fixed: a request with an
unresolved placeholder now panics, and seven checks after a delete asked for an id that never existed (review). `idOf` fails unless exactly
one entity matches. Fix rounds: task 3: 1, task 5: 1 (in task 6), task 7: 1. Gate green at 7b5920f; full e2e green at ad5622c, one commit
earlier (the last commit changes unit tests only). Dispatches of the leg: sonnet 8, opus 0.

## 6. Notes for later legs

- After a delete, ask for the entity by the id taken before it; `{none:KIND}` is only for an entity that never existed.
- With the translation gone, a request by name simply gets the API's 400 or 404. A test that expects a refusal checks the error code.
- Comparing requests before and after does not show that a test lost its point: read what each refusal is about.
- Open test minors: B-188.

## 7. Decision log

1. Start, 2026-12-22, Dan: "start N6, including fixing the bugs."
2. Plan of 23b and 23c, 2026-12-22, Dan: "approved, merge, deploy."
3. Tests, 2026-12-22, Claude: an entity in a test request is written `{kind:key}` and resolved by `f.at` when the request is sent, on top of
   `idOf` (decision 7), so that table tests stay readable.
4. Names test, 2026-12-22, Claude: it wants 400 `invalid_id`, not any 4xx (404 only for blocks and comments, checked against the real id);
   this tightens decision 5.
5. Tests, 2026-12-22, Claude: loops that had become the same request sent twice keep one pass; the only assertion code that was reshaped.
