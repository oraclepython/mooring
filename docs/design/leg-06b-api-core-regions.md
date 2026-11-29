# Leg 6b: remaining core regions — design notes

Status: **built, awaiting Dan's review**, 2026-11-29. Branch
`leg/6b-api-core-regions`. Implements the rest of the architecture's leg 6
row ([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md) §8.2) on
the leg 6a framework
([leg-06a-store-api-core.md](leg-06a-store-api-core.md)). The task plan is
[docs/plans/leg-06b-api-core-regions.md](../plans/leg-06b-api-core-regions.md).

Markers as before: **(Dan)** and **(Claude's call)**.

## 1. Scope

Endpoints for option definitions and option spaces, keys, zones, subnets,
pools and comments. Each one uses leg 6a's machinery:
- the route table, edit funcs and the one write pipeline;
- If-Match, L1/L2/L3 baseline-relative and SelfCheck;
- effects, warnings and pre-existing findings in every write response;
- batches, the OpenAPI parity test, and `?view=deployed`.

It also carries these items from leg 6a's notes §7:
- **Hardware types:** reservations accept hardware types other than ethernet
  (token-ring, fddi, infiniband), as import does.
- **Secret changes:** "secret changed" covers keys wherever they are declared,
  including inside groups. Key write responses include it, not only the draft
  view and diff.
- **Comments:** the comment anchor design (§3), which lifts leg 6a's
  read-only rule R17.
- **A wrong note:** the leg 6a line on duplicate `hardware` is corrected. It
  is not a gap: dhcpd refuses the file too.

**Accepted when:**
- every endpoint has API tests, including refusals that leave the draft
  unchanged;
- a comment added, moved or deleted through the API renders and re-imports
  to the same anchor on the ns10 fixture;
- the secret sweep covers every new route;
- the Postman smoke run is extended to the new resources.

## 2. Resources (Claude's call within §8.2)

- **Natural keys:**
  - subnets by network and prefix length, written `192.168.30.0_24` in URLs
    (the architecture leaves the encoding to the builder);
  - pools by their subnet plus their first range, `…/pools/192.168.30.20-192.168.30.150`;
    a single-address range is `low-low`. A PATCH that changes the first range changes the
    key: the answer carries the new key and a `Location` header, and the old key is a 404;
  - keys and zones by name; zone names keep their trailing dot;
  - option definitions by `space.name`, and option spaces by name.

  Ordinal suffixes are never used as identifiers (leg 5a notes).
- **Subnets and pools** carry options and statements sub-resources, as
  global and hosts do in 6a.
- **Deletes refuse a non-empty container.** A subnet that still holds pools,
  or that hosts are placed in, cannot be deleted. Neither can a key that a
  zone references, or an option space that definitions use.
  - The refusal says what is in the way.
  - A batch can delete the contents and the container together, and L3 runs
    on the final state.
  - Rationale: a cascade would silently remove reservations, which Dan's
    principle forbids.
- **Keys** (Dan's decision, leg 6a §1.3):
  - the secret is write-only;
  - `"[REDACTED]"` anywhere in a body is refused (400);
  - a PATCH without `secret` keeps the stored one;
  - create and PUT require valid base64.

## 3. Comments (Claude's call, following Dan's leg 1 decision)

Dan, leg 1: the syntax tree keeps comments as they are, and an upper layer
associates each comment with its block or region. Leg 6b is that layer for
writes.

- **Resource.** `GET/POST /v1/comments`, `PATCH/DELETE /v1/comments/{id}`.
  - A comment has an anchor, as dhcpres §5.8 anchors:
    - `global`;
    - `reservation:<host>`, optionally with a property, e.g. `fixed-address`;
    - `subnet:<net>`, `pool:<range>`, `zone:<name>`, `key:<name>`;
    - `option_definition:<name>`;
    - `option:<owner>/<name>`, `statement:<owner>/<keyword text>`.
  - It also has a position (`before`, `inline`, `trailing`, `section`) and
    its text, which includes the `#`.
  - Its `id` is derived from anchor, position, text and the ordinal among
    identical comments at that anchor. The ID is stable across unrelated
    edits, and a comment is never addressed by its position in the file.
- **The anchor rule.** A write is accepted only if the rendered file
  re-imports with the comment at the same anchor and position.
  - Leg 6a showed one way this fails: a `before` comment on a subnet's first
    host re-reads as the subnet's `section` comment, because the two are only
    separated by blank lines.
  - The renderer is fixed so a host's `before` comments always re-read as
    that host's: a blank line separates a section group from the first host's
    `before` group, following leg 1's grouping rules.
  - Any placement that still cannot round-trip is refused with a 422 that
    names the anchor it would land on. It never becomes a 500.
- **Embedded comments on resources** stay read-only (R17): editing goes
  through `/v1/comments` only, so there is one write path for comments.

## 4. Open for Dan

None blocking.

## 5. Results

- **Routes:** subnets, pools, option spaces and definitions, keys, zones and
  comments, all in the route table. Batches work across them. Two tests pin
  the headline cases: "delete a subnet's hosts, pools and the subnet in one
  batch" (each delete alone is 409) and "add a key and the zone that uses
  it in one batch" (the zone alone is 422, S-ref-key).
- **Batch codes after a DELETE** (`TestBatchDeleteThenCode`): re-adding the
  deleted host, pool or zone is 422 `undoes_earlier`; editing a deleted
  host, pool or key is 422 `targets_deleted`; editing a deleted subnet is
  `targets_deleted`; adding a pool into a subnet the batch already deleted
  is a plain 404, as nothing is left to conflict with.
- **OpenAPI:** every new route is in the spec and the parity test passes.
  Fixed list schemas: `SubnetList`, `ReservationList`, `PoolList` (and 6a's
  `RevisionList`) were arrays, but the handlers answer an object
  (`{"subnets": [...]}` and so on). A new test
  (`TestOpenAPIListSchemasMatchResponses`) fetches every collection route
  and checks the spec'd key against the response. Import documents the JSON
  form `{"config": "..."}` (D1) beside `text/plain` and
  `application/octet-stream`; a JSON body without a string `config` or with
  unknown fields is 400. This was not built in the earlier tasks, so it was
  done here.
- **Postman CLI 1.73** (`testdata/postman/mooring-6b.json`, local instance on
  127.0.0.1, temp data dir and throwaway token, `-k` for the self-signed
  certificate): 23 requests, 33 assertions, 0 failed. It imports
  `ns10-anon.conf`, adds a subnet and pool, a key and zone (secret never
  echoed), an option space and definition, and a comment; checks 428, the
  masked-secret 400, the unknown-key 422 and three 409 refusals; then removes
  everything in one batch. The instance was stopped afterwards, and the
  server log held no secret.
- **Gate:** `gofmt -l .` empty; `go vet`, `go tool staticcheck`,
  `go test ./...` and `CGO_ENABLED=0 go build ./...` clean;
  `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/...`
  passes; live tests: 3 PASS, 0 SKIP.

## 6. Notes for later legs

**Leg 7** (shared networks, groups, classes, peers and conditionals, on the
same pattern):
- Pair key secrets by folded key name, not by region path with `Group#N`
  ordinals (`draft/secrets.go`); once groups can be added or removed, a
  rotation after a shifted group gets no `secret-changed` effect.
- Key, zone and host/subnet lookups, and the POST duplicate check, skip
  `elsif`/`else` branches.
- Comments in regions that have no routes yet (groups, shared networks,
  classes) are read-only (`read_only_anchor`); give them anchors with their
  endpoints. The `read_only_anchor` message says "leg 7"; reword it.
- A shared-network's last subnet cannot be removed until shared networks
  have endpoints (D2).

**For Dan (silent-failure rule): decisions of 2026-11-29:**
1. No L3 reference check for `omapi-key`: kept as is. Deleting a key that
   an `omapi-key` statement names is refused (D7), but an `omapi-key`
   statement naming an undeclared key can still be written (for example
   through `POST /v1/global/statements`) or imported; `dhcpd -t` refuses
   such a file (final-review probe).
2. A zone with no servers on import: kept as is (D8; import accepts it).
3. A key algorithm outside the known TSIG algorithms is now reported on
   import (D9, `S-key-algorithm`, a warning).

Dan's ruling: the `vendor-option-space` / `site-option-space` declared-space
check is left as is.

**Open minors (deferred):**
- Malformed subnet keys give 404.
- A custom definition that redefines a built-in option name is still parsed
  against the built-in format (loud: a 422 or 500, never silent).
- `lateOptions.resolve` writes into the shared placeholder pointer; insert a
  copy per edit run.
- No test sets a custom option on a pool.
- A whole-list PATCH after an item delete in one batch is `set_twice` (6a
  rule).
- The long algorithm form (`hmac-md5.sig-alg.reg.int`) is outside the
  OpenAPI enum (the L3 check accepts it, D9); the key `secret` is write-only but read back as
  `"[REDACTED]"` (documented).
- Reservations: the `hardware: null` PATCH test asserts only 200; a GET view
  gives `mac: ""` plus `hardware`, so PATCHing a GET body back is 400
  `mac_and_hardware`; for a non-ethernet host `mac` is now `""` (was
  `"type addr"`), and an imported `unknown-<n>` type cannot be PATCHed back
  (visible 400).
- A "lost" comment (re-reads at no anchor) is a renderer defect and is now
  500 `self_check` (Dan, 2026-11-29; see D6); moved or extra stays 422.
- `NewServer` mutates the caller's `*draft.Pipeline` (`CommentPlaces`); the
  comment id is filled before the pipeline check (discarded on refusal).
- Comments: `hasKind`/`onlyHashes` are duplicated (export from `cst`).

## 7. Decisions taken while Dan was away (2026-11-21)

Dan asked me to keep development going on good judgement and to record every
decision for his review. Each entry gives what was decided, why, and the cost
if it is wrong. Smaller build rulings are in the SDD ledger.

1. **Import accepts JSON** (Dan asked whether the API is JSON in and out).
   `POST /v1/import` documents `{"config": "<dhcpd.conf text>"}` as
   `application/json`. `text/plain` and `application/octet-stream` stay as a
   `curl` convenience. Every response stays JSON. Done in Task 7.
   - Why: it makes "JSON in, JSON out" true for every endpoint and breaks
     nothing.
   - Cost if wrong: dropping `text/plain` later is a one-line change.
2. **Empty containers dhcpd refuses get semantic checks**, rather than API
   special cases. Two new checks, each an Error that also refuses import,
   as every condition dhcpd refuses does:
   - `S-sharednet-empty`: a shared-network with no subnet
     (`server/confpars.c:2656`, "empty shared-network decl");
   - `S-pool-no-range`: a pool with no range (`server/confpars.c:1910`).

   Each has `sem:` corpus fixtures against real `dhcpd -t`.
   - Why: the Task 1 review found that deleting a shared-network's only
     subnet left a file dhcpd refuses. The corpus never tested the empty
     forms, so import was blind to them too. Through L3 the API refuses
     these changes. A batch that removes the container as well will work
     once shared-networks have endpoints (leg 7); until then a
     shared-network's last subnet cannot be removed through the API.
   - Cost if wrong: none, since dhcpd refuses these files anyway. A config
     already in this state could not have been running.
3. **Pools: exact duplicate permits refused; the key is the first-written
   range.**
   - A PATCH whose `permits` list repeats the same line gives a 422, the
     same rule as for global statements (6a R9). dhcpd ignores duplicates,
     and order does not matter to it, but a doubled line in a list the
     client sent is a mistake.
   - A pool's URL key is its first range *as written*, not the lowest.
     Reordering `ranges` moves the URL; the response gives the new key and a
     `Location` header.
   - Why: consistency with 6a, and a URL rule a client can predict.
   - Cost if wrong: none for dhcpd; a client that sends duplicates must drop
     them.
4. **Option definitions: the format is dhcpd's type text, and custom
   options work end to end.**
   - `format` is written as in dhcpd.conf (`array of ip-address`,
     `unsigned integer 8`). Input is normalised to dhcpd's spelling. Why:
     operators read and write it that way, and it round-trips exactly with
     import.
   - The write pipeline itself classifies a render self-check failure: if
     the rendered result fails to re-import, the edit caused it and the
     answer is 422; a render or diff defect stays 500. The handler-level
     check is removed. Why: one place decides, and real renderer bugs stay
     visible as internal errors.
   - Option text is parsed against the definitions in the draft, so an
     option defined through the API can be set through any options route,
     also later in the same batch. Why: without it, Task 3 delivered
     definitions nothing could use. The review found this gap.
   - A definition still used anywhere (also inside expressions and
     `elsif`/`else` branches) cannot be deleted: 409 naming the users.
   - Cost if wrong: a 422 vs 500 classification error. The tests pin both
     sides.
5. **Batch conflict rule fixed (a leg 6a defect).** Two operations on
   *different* options or statements of the same subnet or host were
   refused as "targets deleted". The "targets something deleted" rule now
   only fires when the deleted item is the target or one of its ancestors.
   Why: the old rule refused valid batches. Cost if wrong: none; "set twice"
   and "undo" keep their own checks.
6. **Comments: a section group above a host's before comments, and one
   comment check for every write** (Task 6).
   - The renderer closes a section group with a blank line when the head
     host has before comments. Under leg 1's grouping rules that group then
     parses as a free `CommentGroup`, so the importer, which is the upper
     layer leg 1 leaves association to, reads it back as a section group.
     It does so only where that is a fixed point of render:
     - the group's first line is only `#`;
     - it is directly above a top-level host with before comments and no
       section group of its own;
     - that host is the first top-level host, in model order, with a fixed
       address in the subnet the group resolves to;
     - that subnet gets no other section group.

     Otherwise the group stays free. The CST is unchanged. Why: it is the
     only way the 6a repro (a before comment on host001) re-reads at its
     anchor, and the fixed-point condition keeps the import of existing
     files byte-identical. Cost if wrong: a divider group in that exact
     shape imports as a section rather than a free group. Re-rendering
     writes it back in place, and ns10 has no such shape.
   - The anchor rule is a pipeline check on every write, not only on
     comment writes. It runs before the self-check's comparison, on the
     same render and re-import. Any comment that re-reads at another anchor
     or position is a 422 `anchor_moved`. The message names the comment
     by its id (never its text), so the operator can PATCH or DELETE it,
     and where it lands, or says it lands nowhere. Why: a non-comment write (a
     delete or a host move) can leave the shape above, and it was a 500.
     Cost if wrong: such a write is refused, and the client removes or
     moves the comment first.
   - Dan's decision, 2026-11-29: a lost comment (its text re-reads at no
     anchor) is a renderer defect, so 500 `self_check`; a moved or extra
     comment stays 422 `anchor_moved`.
   - Anchors beyond the list in §3:
     - `option_space:<name>`, because spaces have routes and comments;
     - `GET /v1/comments/{id}`.

     A statement anchor carries the statement's rendered text, so editing
     a statement's arguments changes the ids of its comments. In keys and
     zones the anchor is the keyword alone, so a secret is never part of an
     anchor. Comments in regions without endpoints (leg 7) are listed as
     `path:<model path>`, read-only (422 `read_only_anchor`). Cost if
     wrong: ids are not stable across argument edits, which matches §3's
     "unrelated edits".
7. **An `omapi-key` statement is a user of its key** (final review).
   `DELETE /v1/keys/{name}` refuses a key that an `omapi-key` statement
   names, at any depth, with 409 `in_use` naming the statements, exactly
   as for zones. A batch that deletes the statement and the key together
   succeeds. A new key is placed before its first use, an `omapi-key`
   statement included.
   - Why: deleting such a key left a file dhcpd refuses (an `omapi-key`
     naming an undeclared key, exit 1 under `dhcpd -t` in the final-review
     probe), and no L3 check covers `omapi-key` (§6).
   - Cost if wrong: none for dhcpd; a client deletes the statement first,
     or in the same batch.
8. **A zone needs a server** (final review). A `POST /v1/zones` or
   `PATCH /v1/zones/{name}` that leaves a zone with neither `primary` nor
   `secondary` is a 422 `zone_no_server`. Probe first: real `dhcpd -t`
   (the pinned 4.4.3-P1 image of `dhcpdtest`) accepts such a zone, with a
   key or with an empty body, so this is an API refusal, not an L3 check;
   import still accepts a file that has one.
   - Why: such a zone configures no server for its DNS updates; dhcpd
     accepts the file, so any problem would only show at runtime (Dan's
     silent-failure rule). Refusing it at write time is the only signal
     the API gives. dhcpd's runtime behaviour for it was not probed.
   - Cost if wrong: a client that wanted an empty zone placeholder must
     give it a server; reporting such zones on import (an L3 Warning)
     would be a later change.
9. **A key algorithm dhcpd does not know is reported on import**
   (Dan's decision, 2026-11-29). New L3 check `S-key-algorithm`
   (`semantic.KeyAlgorithms`), at any scope, in groups too. The finding
   names the key and the algorithm, never the secret. Known algorithms are
   `catalogue.TSIGAlgorithms`, alone or with the `.sig-alg.reg.int`
   suffix, compared case-insensitively as dhcpd does; the list is not
   duplicated. Probe first: real `dhcpd -t` (the pinned 4.4.3-P1 image of
   `dhcpdtest`) accepts a key with `hmac-foo`, with the long form
   `hmac-md5.sig-alg.reg.int`, and with a key in a group. So the severity
   is Warning, not an Error: dhcpd would only fail when the key signs a
   DDNS update. A warning never refuses import or a write, and it is
   not a "new L3 error", so it does not stop unrelated writes on a file
   that already carries it; it shows in the `warnings` of each write
   until the key is corrected. The key routes already restrict the
   algorithm to the enum, so only an imported key can carry one. `sem:`
   corpus fixtures (`S-key-algorithm:*`) record the dhcpd verdicts.
   - Why: Dan's rule that Mooring prevents, or detects and reports,
     anything dhcpd fails at silently.
   - Cost if wrong: none for dhcpd or the files. If an algorithm dhcpd
     does support is missing from `catalogue.TSIGAlgorithms`, it is
     reported as a warning, and the list is the one place to fix. A
     long-form name is judged by its short part, so
     `hmac-sha256.sig-alg.reg.int` passes though dhcpd's registry names
     only the md5 long form (not probed at DDNS time).
