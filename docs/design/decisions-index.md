# Decisions index

One line per decision across all legs: the cheap entry point for a fresh
session. **The leg notes stay the source of truth**; follow the link for the
reasoning, cost and exact wording. Loose ends are in
[`../backlog.md`](../backlog.md).

IDs use each leg's own IDs where they exist (`6a-R17`, `6b-D4`, `5b-§2.3`).
Where a leg has none, they are `<leg>-1`, `<leg>-2`, ... in table or list
order. IDs marked "(session)" come from Dan's 2026-11-29 to 2026-12-01 answers
and are not (all) written in the leg note yet. "Who": Dan, Claude's call, or
"Claude → Dan" (Claude's call later confirmed or changed by Dan). Swept
2026-12-25 (legs 29, 30), 2026-12-24 (legs 26, 27, 28), 2026-12-22 (legs 21, 22, 23, 24), 2026-12-18 (legs 19, 20; 17d, 17e, 18b), 2026-12-17 (legs 17c2, 18a), 2026-12-12 (legs 16a, 16b, 17b; tracking and process), 2026-12-11 (leg 15e; leg 15d; live DNS session, fixes #52/#53), 2026-12-10 (legs 15a, 15b-1, 15b-2, 15b-3, 15c), 2026-12-05, including legs 7b, 12, 9a, the front-end design, 10a, 10b, 10c, the entity-ids design, 13a, 13b, 9b, 14a and 14b.

## Architecture (Dan's decisions only)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| arch-1 | The API is the single source of truth for the whole `dhcpd.conf`; the live file is read once, at the first deployment | Dan | [arch §1](2026-11-19-mooring-design.md#1-intent) |
| arch-2 | Dedicated endpoint per region; a request can only express what its region allows | Dan | [arch §1](2026-11-19-mooring-design.md#1-intent) |
| arch-3 | Target-agnostic core; site rules are an optional profile | Dan (goal), Claude (split) | [arch §2](2026-11-19-mooring-design.md#2-constraints) |
| arch-4 | Every Mooring component runs as a Docker container | Dan | [arch §2](2026-11-19-mooring-design.md#2-constraints) |
| arch-5 | Draft, then explicit deployment, with rollback to any earlier deployment (option B) | Dan | [arch §3](2026-11-19-mooring-design.md#3-approaches-considered) |
| arch-6 | Go; SQLite JSON document per revision plus relational tables; `modernc.org/sqlite`; bearer token; parser first | Dan | [arch §3](2026-11-19-mooring-design.md#3-approaches-considered) |
| arch-7 | Restart helper in its own container; no Docker socket in the API container | Dan | [arch §9.2](2026-11-19-mooring-design.md#92-mooring-helper-dans-choice-protocol-is-claudes-call) |
| arch-8 | Expressions are typed trees (option C, G4) | Dan | [arch §5.5a](2026-11-19-mooring-design.md#55a-expressions-conditionals-and-events-dan-option-c) |
| arch-9 | Principle: close dhcpd's silent failures (prevent, or detect and report) | Dan, 2026-11-20 | [arch §2](2026-11-19-mooring-design.md#2-constraints) |
| arch-10 | Self-check on every render | Dan, 2026-11-19 | [arch §5](2026-11-19-mooring-design.md#5-the-dhcpdconf-language-layer) |
| arch-11 | One bearer token for v1; named and read-only tokens later | Dan, 2026-11-20 | [arch §15](2026-11-19-mooring-design.md#15-open-questions-for-dan) |
| arch-12 | Clustering is a future direction (application-layer replication), not a planned leg | Dan, 2026-11-20 | [arch §6.4](2026-11-19-mooring-design.md#64-future-direction-clustering-dan-2026-11-20-not-a-planned-leg) |
| arch-13 | Omitting a secret on PATCH keeps it; `[REDACTED]` in a write is a 400 | Dan, 2026-11-20 | [arch §8](2026-11-19-mooring-design.md#8-the-api) |
| arch-14 | A batch is all or nothing; L3 runs once on the final state | Dan (dhcpres #36) | [arch §8](2026-11-19-mooring-design.md#8-the-api) |
| arch-15 | Legs: each on its own branch, ends with Dan's review and approval before the next starts | Dan | [arch §13](2026-11-19-mooring-design.md#13-build-order-legs-and-repository-layout) |

## Leg 1: lexer, CST, printer

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 1-1 | IP addresses and generic zone labels stay as they are in the anonymised fixture | Dan | [leg-01 §8](leg-01-lexer-cst.md#8-settled-with-dan-2026-11-19) |
| 1-2 | `Interior` comments are kept in the CST; anchoring them is the job of the model and API layers (legs 5 to 7), not the parser; leg 5 must anchor every one rather than refuse it | Dan | [leg-01 §8](leg-01-lexer-cst.md#8-settled-with-dan-2026-11-19) |

## Leg 2: statement catalogue

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 2-1 | ns10's 34 `ddns-txt` lines: test before deciding (dhcpd plus throwaway DNS in local containers), then choose remove / drop on import / carry through (still open, backlog B-034) | Dan | [leg-02 §7](leg-02-catalogue-statements.md#7-open-for-dan) |
| 2-2 | ns10 runs the pinned `wastrachan/dhcpd@sha256:12f3...` image, the same as the test harness | Dan | [leg-02 §7](leg-02-catalogue-statements.md#7-open-for-dan) |

## Leg 3: option catalogue

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 3-1 | Refuse redefining a built-in option unless the definition is identical | Dan | [leg-03 §3](leg-03-catalogue-options.md#3-settled-with-dan-2026-11-19) |
| 3-2 | Accept `option server.<parameter>` with the plain form's placement and no-effect rules | Dan | [leg-03 §3](leg-03-catalogue-options.md#3-settled-with-dan-2026-11-19) |
| 3-3 | `dhcp-lease-time` / `dhcp-message-type` are "no effect" although BOOTP and leasequery replies still carry them | Dan | [leg-03 §6](leg-03-catalogue-options.md#6-confirmed-by-dan-2026-11-19) |
| 3-4 | `option-overload`, `dhcp-requested-address`, `agent.*`, `associated-ip` accepted in leg 3; refusal rule left to leg 5 (became warnings, 5b-§2.1) | Dan | [leg-03 §6](leg-03-catalogue-options.md#6-confirmed-by-dan-2026-11-19) |
| 3-5 | Registry-policy refusals (code outside the space's width, code clash, duplicate/malformed space), arrays only last in a record format | Claude's call | [leg-03 §4](leg-03-catalogue-options.md#4-results-built-2026-11-19) |

## Leg 4: expressions, conditional and event blocks

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 4-1 | `execute` is Unsupported (refused everywhere): a written config must never run commands on ns10 | Dan | [leg-04 §2](leg-04-expressions.md#2-settled-with-dan-2026-11-19) |
| 4-2 | Support `define` (user functions) and `return`; parameters typed "any", calls checked by arity | Dan | [leg-04 §2](leg-04-expressions.md#2-settled-with-dan-2026-11-19) |
| 4-3 | `log (fatal, ...)` is refused everywhere, not only globally | Claude → Dan (2026-11-20) | [leg-04 §5](leg-04-expressions.md#5-confirmed-by-dan-2026-11-20) |

## Leg 5a: model, import, renderer

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 5a-1 | Split leg 5 into 5a (model and round trip) and 5b (semantics) | Dan | [leg-05a §0](leg-05a-model-render.md#0-splitting-leg-5-dan-2026-11-20) |
| 5a-2 | ns10's `ddns-txt` lines stay `Verbatim` until the DNS test decides | Dan | [leg-05a §3](leg-05a-model-render.md#3-settled-with-dan-2026-11-20) |
| 5a-3 | Masked-secret input: a write body holding `[REDACTED]` is refused (provisional in 5a; settled as 6a-3) | Claude → Dan | [leg-05a §5](leg-05a-model-render.md#5-notes-for-later-legs) |
| 5a-4 | Numbers at dhcpd's atoi sites are decimal only (`ShapeDecimal`) | Claude's call | [leg-05a §5](leg-05a-model-render.md#5-notes-for-later-legs) |

## Leg 5b: semantics

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 5b-§2.1 | Harmful-but-sent options are accepted with a warning (`S-harmful-option`) saying what dhcpd will do | Dan | [leg-05b §2](leg-05b-semantics.md#2-open-for-dan) |
| 5b-§2.2 | C6: DDNS zone gap is an error, applied relative to the existing file (a new gap is refused; an existing one is reported, blocks nothing) | Dan | [leg-05b §2](leg-05b-semantics.md#2-open-for-dan) |
| 5b-§2.3 | R10: duplicate MAC / client ID scoped by shared network; S-dup-mac, S-dup-client-id errors | Dan | [leg-05b §2](leg-05b-semantics.md#2-open-for-dan) |
| 5b-§5.1 | S-id-shadow is a warning; the same fixed address on two hosts with different MACs stays an error | Dan | [leg-05b §5](leg-05b-semantics.md#5-approved-by-dan-2026-11-20) |
| 5b-ruling10 | S-ref-group-dup (host naming a group declared twice) is refused at import, as dhcpd -t does | Claude → Dan | [leg-05b §3](leg-05b-semantics.md#3-results-built-2026-11-20) |
| 5b-ruling12 | Host-chain model for hardware and client-ID lookups (cited from mdb.c / dhcp.c) | Claude → Dan | [leg-05b §2](leg-05b-semantics.md#2-open-for-dan) |
| 5b-3 | Import refuses only what dhcpd itself refuses; everything else is reported in `ImportReport.Semantic` (baseline-relative, R24) | Claude → Dan | [leg-05b §3](leg-05b-semantics.md#3-results-built-2026-11-20) |
| 5b-4 | Finding IDs are anchored for stability (check plus subject key from the nearest named ancestor) | Claude's call | [leg-05b §4](leg-05b-semantics.md#4-notes-for-later-legs) |

## Leg 6a: store and API core

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 6a-0 | Split leg 6 into 6a (store, API core, global, reservations) and 6b (remaining regions) | Dan | [leg-06a §0](leg-06a-store-api-core.md#0-splitting-leg-6-dan-2026-11-20) |
| 6a-1 | Storage: ent over SQLite (`modernc.org/sqlite`); replication would be application-layer | Dan | [leg-06a §1](leg-06a-store-api-core.md#1-decisions-2026-11-20) |
| 6a-2 | Keep clustering open cheaply: writes only via ent, UUIDv7 revision IDs, append-only revisions | Claude's call | [leg-06a §1](leg-06a-store-api-core.md#1-decisions-2026-11-20) |
| 6a-3 | `[REDACTED]` anywhere in a write body is a 400; PATCH omitting `secret` keeps it | Dan | [leg-06a §1](leg-06a-store-api-core.md#1-decisions-2026-11-20) |
| 6a-4 | One bearer token, stored as SHA-256, shown once | Dan | [leg-06a §1](leg-06a-store-api-core.md#1-decisions-2026-11-20) |
| 6a-5 | `ddns-txt` lines stay `Verbatim` (import warning) until the container DNS test | Dan | [leg-06a §1](leg-06a-store-api-core.md#1-decisions-2026-11-20) |
| 6a-R1 | `Effect` placeholder in T3, filled and moved by T4 | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R2 | Write handlers are decode, `editX`, `Pipeline.Apply`; batch reuses the edit funcs | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R3 | A masked model Render refuses renders with a placeholder secret | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R4 | Postman runs a local collection against the local instance only | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R5 | API writes never contain `include` (refused at L2) | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R6 | An audit-write failure is logged and counted, never failing the request | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R7 | A secret-only change is reported as "secret changed", never the value | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R8 | Import takes text/plain, octet-stream or no type; form-urlencoded is 415 | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R9 | Duplicate param/option in a scope is 409; ambiguous PUT/DELETE is 409; PATCH edits in place | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R10 | Remaining items are listed read-only as `other` (400 `read_only` on write) | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R11 | Change renames are persisted (migration 0002) and composed for Effects | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R12 | `POST /v1/reservations` answers 201 with Location | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R13 | Batch capped at 1000 operations | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R14 | Host identity changes (address, hardware, client ID) are effects | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R15 | `"[REDACTED]"` in any string of a write (single or batch) is 400 `masked_secret` at its JSON path | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R16 | A write identical to the head commits nothing: 200, same ETag, `changed: false` | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-R17 | `comments` is read-only on every 6a write (400 `read_only`) until 6b's comment endpoints | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |
| 6a-T | Token rotation by `token list` and `token delete`; `serve` warns when no token exists | Claude → Dan | [leg-06a §6](leg-06a-store-api-core.md#6-results) |

## Leg 6b: remaining core regions (D1 to D9 taken while Dan was away, 2026-11-21)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 6b-D1 | Import also accepts JSON `{"config": "..."}`; text/plain stays as a curl convenience | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D2 | Empty containers dhcpd refuses get semantic checks (`S-sharednet-empty`, `S-pool-no-range`) rather than API special cases | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D3 | Pools: exact duplicate permits refused; the pool key is the first range as written | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D4 | Option definitions: format is dhcpd's type text; custom options work end to end; render self-check failure is 422, renderer defect stays 500; a definition still in use cannot be deleted (409) | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D5 | Batch conflict rule fixed (a 6a defect): "targets deleted" fires only for the target or its ancestors | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D6 | Comments: section group above a host's before comments; one comment check on every write (422 `anchor_moved`). Amendment: a lost comment is a renderer defect, 500 `self_check` | Claude's call; amendment Dan (2026-11-29) | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D7 | An `omapi-key` statement is a user of its key: deleting such a key is 409 `in_use` | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D8 | A zone needs a server: PATCH/POST leaving neither primary nor secondary is 422 `zone_no_server` | Claude's call | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-D9 | A key algorithm dhcpd does not know is reported on import (`S-key-algorithm`, warning) | Dan (2026-11-29) | [leg-06b §7](leg-06b-api-core-regions.md#7-decisions-taken-while-dan-was-away-2026-11-21) |
| 6b-§6.1 | No L3 reference check for `omapi-key`: an `omapi-key` naming an undeclared key stays writable and importable | Dan (2026-11-29) | [leg-06b §6](leg-06b-api-core-regions.md#6-notes-for-later-legs) |
| 6b-§6.2 | A zone with no servers on import: kept as is (import accepts it; D8 refuses only at write) | Dan (2026-11-29) | [leg-06b §6](leg-06b-api-core-regions.md#6-notes-for-later-legs) |
| 6b-§6.3 | The `vendor-option-space` / `site-option-space` declared-space check is left as is | Dan | [leg-06b §6](leg-06b-api-core-regions.md#6-notes-for-later-legs) |

## Leg 7a: shared networks, groups, classes, failover peers

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 7a-1 | Stable group IDs: anonymous groups get a Mooring ID kept in the model (not in the file), surviving edits, renders and re-imports; named groups also addressable by name | Dan (2026-11-29) | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-2 | Group ID form `g-` + 8 lower-case hex, random, never rendered | Claude's call | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-3 | Shared networks keyed by name; subnets inside stay addressable by network and are also listed under it | Claude's call | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-4 | Classes keyed by name, subclasses by `{class}/{data}`; match expressions as text in 7a | Claude's call | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-5 | Failover peers keyed by name; deleting a referenced peer or class is 422 (`S-ref-peer`, `S-ref-class`) | Claude's call | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-6 | Deletes never cascade: non-empty shared network, group or class is 409; the same deletes in one batch succeed | 6b rule | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-7 | Placement of a new region: after the last region of the same kind in its parent, else at the end | Claude's call | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-8 | The 6b carries (secret pairing by folded name, `elsif`/`else` lookups, new comment anchors, last-subnet removal in a batch) | 6b notes | [leg-07a §2](leg-07a-api-regions.md#2-decisions) |
| 7a-§7.2 | Class expressions: refuse only `match` with `spawn with` (409 `exists`); `match if` with `match` stays writable (dhcpd -t is the reference) | Claude's call | [leg-07a §7](leg-07a-api-regions.md#7-decision-log) |
| 7a-§7.3 | Custom options in class match expressions parsed after the model's definitions | Claude's call | [leg-07a §7](leg-07a-api-regions.md#7-decision-log) |
| 7a-§7.4 | A key, zone, class or subclass in a conditional shows `path:<model path>` as parent (replaced in 7b) | Claude's call | [leg-07a §7](leg-07a-api-regions.md#7-decision-log) |
| 7a-§7.5 | Final-review fixes: L3 checks `S-peer-incomplete`, `S-peer-dup`, `S-class-submatch` refuse, `S-subclass-dead` warns; shared-network case folding kept and documented; nested-network parents refused as `invalid_parent` | Claude's call | [leg-07a §7](leg-07a-api-regions.md#7-decision-log) |

## Leg 7b: conditionals, events, functions, expression trees

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 7b-1 | Block IDs `b-` + 8 hex on the 7a group-ID mechanism; `elsif`/`else`/`case`/`default` addressed inside their block | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-2 | Routes `/v1/{scope}/blocks` and `/v1/blocks/{id}`; nested via `/v1/blocks/{id}/blocks` | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-3 | Expression JSON tree shape (`call`, `op`, `not`, `string`, `number`, `hex`, `option`, `var`); every field takes a tree or `{"text": ...}`; views return both | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-4 | Types checked by the expression catalogue; a type error is 422 naming the node path | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-5 | Block bodies parsed in the block's context; comment anchors `block:<id>` | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-6 | A block DELETE removes it whole; a called `define` is not deleted (409) | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-7 | `path:` parent labels from 7a become `block:<id>` (+ branch) | Claude's call | [leg-07b §2](leg-07b-api-blocks.md#2-decisions-claudes-calls) |
| 7b-§7.2 | Constructs dhcpd -t accepts but fail or shadow silently at run time (repeated event, redefined function, repeated parameters, undefined or wrong-arity call, number-lexed names) are refused at the write | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§4.1 | A hex case value in a data switch is decoded as a string literal of those bytes (round-trips) | Claude's call | [leg-07b §4](leg-07b-api-blocks.md#4-progress-checkpoint-2026-12-01) |
| 7b-§4.2 | The switch `body` (statements before the first label) is dropped; sent → 400 `no_meaning` | Claude's call | [leg-07b §4](leg-07b-api-blocks.md#4-progress-checkpoint-2026-12-01) |
| 7b-§4.3 | Changing a switch's expression type re-checks every case of the result | Claude's call | [leg-07b §4](leg-07b-api-blocks.md#4-progress-checkpoint-2026-12-01) |
| 7b-§4.5 | Importer gap was stale: dhcpd refuses only reading a hex-like param or an all-digit param, both already refused at import (L4); no new L3 Error | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.3 | Task 3 fix round: hex case value in a data switch is a string; no switch `body`; re-check cases on `expr` change; repeated branch refs are 400 | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.4 | Correction of 7b-§4.5 (stale importer gap); three `type:define-param-*` fixtures pin the verdicts | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.5 | `define fn(ab)` (all-hex param) is a Warning, not an Error | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.6 | Task 5 skipped; Task 6 slimmed (no Postman); README refresh folded in; all subagents on sonnet | Dan (2026-12-01) | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.7 | Task 6 split for sonnet into 6b, 6a, 6c, 6d | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.8 | Final review: nested re-check scope, numbers > 2^31, text-form node cap deferred (B-070, B-038, B-071) | Claude's call | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-§7.9 | A define reading a name nothing binds: API 422 `unbound_read`, importer Warning `S-define-unbound-read` (B-066) | Dan | [leg-07b §7](leg-07b-api-blocks.md#7-decision-log) |
| 7b-S1 | Skip Task 5 (class match expressions as JSON trees); expressions stay text-only for classes (backlog B-001) (session) | Dan (2026-12-01) | [backlog](../backlog.md) |
| 7b-S2 | Slim Task 6: no Postman update for 7b (session) | Dan (2026-12-01) | [backlog](../backlog.md) |
| 7b-S3 | Refresh the stale top-level `README.md` inside Task 6 (session) | Dan (2026-12-01) | [backlog](../backlog.md) |

## Leg 8a: the API container

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 8a-1 | Config folder mounted read-only in 8a (superseded by 8b-1) | Dan | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-2 | Delivery: build on the laptop, `docker save \| ssh ns10 docker load`, compose references the version tag; no registry | Dan | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-3 | Leg named 8a; the table's leg 8 becomes 8b | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-4 | Distroless static base and `golang:1.27` builder, pinned by digest; `CGO_ENABLED=0` | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-5 | Version from `git describe`; image tag `mooring-api:<version>`; `-dirty` builds refused | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-6 | Image ID (not digest) recorded and checked across `docker save`/`load` | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-7 | `.dockerignore` excludes all but `go.mod`, `go.sum`, `cmd/`, `internal/` (no `template/` in the build) | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-8 | `mooring-api healthcheck` subcommand for Docker's HEALTHCHECK | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-9 | A second compose project (`deploy/compose.yml`), not an edit of ns10's isc-dhcp compose; host values from `.env` | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-10 | Hardening: read-only, `cap_drop: ALL`, no-new-privileges, user 1000:1000, restart `unless-stopped`, log rotation | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-11 | `MOORING_BIND` and `MOORING_TLS_HOSTS` required | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-12 | Data volume is a host bind directory (`MOORING_DATA_DIR`, 1000:1000, mode 700) under the project directory | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-13 | Host layout `/dockerdata/<project>/compose.yml` with data beneath; ns10: `/dockerdata/mooring/` | Dan | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-14 | Host port above 8443 (`MOORING_PORT`, example 18443); the container listens on 8443 | Dan (above 8443), Claude (18443) | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-15 | Adopt (`POST /v1/live/adopt`) is built | Dan | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-16 | Render to the data volume: `mooring-api render` writes `/data/staged/dhcpd.conf` (secret included, mode 600), prints path and SHA-256 only; `GET /v1/export` stays masked | Dan (2026-11-29) | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-17 | `serve` refuses to start when the data dir is not writable; warns when wider than 700 | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |
| 8a-18 | Live file path is configuration; unset gives 404 `no_live_file`, unreadable 503 `live_unreadable` | Claude's call | [leg-08a §2](leg-08a-api-container.md#2-decisions) |

## Leg 8b: restart helper and deployments

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 8b-1 | The API writes the config folder (`/config` becomes rw); the helper only tests, restarts and waits (2026-11-29) | Dan | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-2 | Helper hardening: no network, read-only, `cap_drop: ALL`, only the Docker socket and `/run/mooring`; socket 0660 | Claude's call (arch §9.2) | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-3 | Helper speaks the Docker Engine API over the socket with `net/http` (no CLI, no SDK) | Claude's call | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-4 | Target container, config dir, start marker and timeouts come from the helper's environment, never from requests | Claude's call (arch §9.2) | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-5 | `dhcpd -t` by exec in the running isc-dhcpd; the API writes the test file (0600) and always deletes it | Dan (2026-11-29) | [leg-08b §4](leg-08b-helper-deploy.md#4-dans-answers-2026-11-29) |
| 8b-6 | `wait-ready` succeeds on the start marker after `since`; fails if not running, restarting, or RestartCount grew | Claude's call | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-7 | Drift = live differs from the last deployed revision; 409 `drift` stops deployments, reads keep working (byte rule replaced by 8c-1) | Claude's call (arch §9.4) | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-8 | Backups next to the live file (same owner/group/mode) plus `/data/backups/`; never pruned | Claude's call (arch §9.1) | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-9 | Install by temp file, fsync, rename over `dhcpd.conf`, fsync the folder | Claude's call (arch §9.1, R23) | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-10 | Restart wait 30 s (`MOORING_RESTART_WAIT_S`); helper timeout 60 s; one deployment at a time (409 `deployment_running`) | Claude's call | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-11 | Deployment row (UUIDv7, statuses `applied`/`failed`/`restored`/`restore_failed`/`interrupted`, rendered SHA-256, backup name); migration 0004 | Claude's call | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-12 | Adopt (8a) stays for hand installs; README §9 is the manual fallback | Claude's call | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-13 | `restore_failed` is loud: 500 `restore_failed`, WARN, status kept on the deployment row | Claude's call (silent-failure rule) | [leg-08b §2](leg-08b-helper-deploy.md#2-decisions) |
| 8b-14 | Leg 8c takes reconcile, DDNS log feedback and audit retention (the 8c split) | Dan (2026-11-29) | [leg-08b §4](leg-08b-helper-deploy.md#4-dans-answers-2026-11-29) |
| 8b-S1 | `MOORING_TARGET_STOP_S=2` on ns10 (dhcpd ignores SIGTERM); `init: true` is the cleaner fix, parked (backlog B-048) (session) | Dan (2026-11-29) | [leg-08b §6](leg-08b-helper-deploy.md#6-notes-for-later-legs) |

## Leg 8c: reconcile, DDNS feedback, audit retention (all Claude's calls, Dan away, 2026-11-30)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 8c-1 | Drift = live not semantically equal to the base (`equiv.Diff` empty, comments included, no secret change); a layout-only difference is not drift | Claude's call | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-2 | Reconcile needs an empty draft (409 `draft_not_empty`); no rebase | Claude's call | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-3 | Reconcile imports the live file with the import rules, records a revision with cause `reconcile`, no deployment or restart; no drift gives 200 `changed: false` | Claude's call (arch §9.4) | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-4 | Reconcile also resolves 8b's `deploy_unrecorded` after a restore | Claude's call | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-5 | DDNS feedback: helper op `ddns-log`; API `GET /v1/ddns` and `ddns_failures` on read; no background polling; never queues ahead of a deployment | Claude's call | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-6 | Unauthenticated requests: one aggregate audit row per minute, not one per request | Claude's call | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-7 | Audit retention: `MOORING_AUDIT_RETENTION_DAYS` (default 365, 0 keeps); revisions, deployments, backups never pruned | Claude's call | [leg-08c §2](leg-08c-reconcile-ddns.md#2-decisions-claudes-calls-dan-away-also-in-7) |
| 8c-§7.3 | `ddns-log` try-locks the helper (409 `helper_busy`); 10 s scan cap returns lines so far with `partial` | Claude's call | [leg-08c §7](leg-08c-reconcile-ddns.md#7-decision-log) |
| 8c-§7.4 | Newest 200 matching lines with `total`; `ddns_failures` only on `?ddns=1` and only for the latest applied deployment; no `until` | Claude's call | [leg-08c §7](leg-08c-reconcile-ddns.md#7-decision-log) |
| 8c-§7.5 | M10 (hard-link restore) built and reverted: backups stay immutable copies | Claude's call | [leg-08c §7](leg-08c-reconcile-ddns.md#7-decision-log) |
| 8c-§7.6 | `MOORING_AUDIT_RETENTION_DAYS` added to `compose.yml` (API only) and `.env.example` | Claude's call | [leg-08c §7](leg-08c-reconcile-ddns.md#7-decision-log) |
| 8c-§7.7 | README §10 is "Upgrading from leg 8b" (8a upgrade becomes §10a); the hand first install is no longer required before the first deployment | Claude's call | [leg-08c §7](leg-08c-reconcile-ddns.md#7-decision-log) |

## Leg 12: API cleanup (2026-12-01)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 12-1 | Malformed subnet key → 400 `invalid_key` (well-formed, absent → 404) | Dan | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |
| 12-2 | B-004 (custom definition redefining a built-in) stays parked; B-009 (`mac`/`hardware` round trip) documented only | Dan | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |
| 12-3 | Leg 11 (cut-over) recorded as done (2026-11-29/30 via 8a/8b); no first hand install needed before the first deployment (B-065) | Dan | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |
| 12-4 | Self-check order: structure (`render.CompareStructure`) → comment check → full compare | Claude's call | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |
| 12-5 | B-002 closed without a fix: statement routes manage no expression statements; block bodies parse after definitions | Claude's call | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |
| 12-6 | Long TSIG form documented as read-back only, not in the write enum | Claude's call | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |
| 12-7 | B-005, B-010 dropped (single-run edits; intended `CommentPlaces`) | Claude's call | [leg-12 §7](leg-12-api-cleanup.md#7-decision-log) |

## Leg 9a: site profile mechanism and ns10 checks (2026-12-03)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 9a-1 | Profile data in the revision document (`profiles`), model_version 2, upgrade on read, rows never rewritten | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-1 | Pairs derived from names `X`/`Xads`; no stored links, no link-twin | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-1 | Profile errors block baseline-relatively (R24); profile warnings shown on every write | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-1 | Profile errors never refuse reconcile or restore; reported and carried as pre-existing | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-1 | `ns10-orphan`: a subnet delete must carry its range delete (one batch) | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-1 | Record-only deployment/restore when the target renders like the base: no write, no dhcpd -t, no restart, no backup | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-1 | AdGuard/Technitium addresses, VLANs 30/40 and the `ads` suffix are ns10 profile constants | Claude → Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-2 | Leg 9 split: 9a checks, 9b reservation-pairs and free grid | Dan | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-3 | Subnet key grammar shared via `model.ParseSubnetKey`/`CanonSubnetKey` | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-4 | `semantic.Places` exported so profile findings use core IDs and paths | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-5 | Profile reads answering non-200 are problem documents | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-6 | ns10 may import `internal/draft` and `internal/validate`, never `internal/api` | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-7 | Record-only acceptance by helper call log and file ModTime, no dhcpd-container e2e | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-8 | Record-only deployments neither start nor end a DDNS window | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-9 | One fixed message per ns10 finding kind (the API view shows no ID or kind) | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |
| 9a-10 | A restore stores the target re-encoded as the current model version, encoded before install | Claude's call | [leg-09a §7](leg-09a-profile-checks.md#7-decision-log) |

## Leg 10: web front end (design 2026-12-03)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| fe-D1 | Business logic lives in the backend, never in the front end | Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-D2 | The UI covers every API operation (import and token CLI aside) | Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-D3 | Multi-step operations run as one batch; the UI composes, the backend decides | Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-D4 | Batch dry run (L1–L4, stores nothing), built before any front-end code | Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-D5 | Log in with the existing API token; server-side session cookie | Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-D6 | One container, one origin: `mooring-api` serves the embedded UI | Claude's call | [frontend design](2026-12-03-frontend-design.md) |
| fe-D7 | No secret reaches the browser beyond what the API returns; token never stored in JS | Claude's call | [frontend design](2026-12-03-frontend-design.md) |
| fe-1 | Svelte 5 + SvelteKit static SPA, TS, client typed from `openapi.json` | Claude → Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-2 | Legs 10a (backend) – 10d, before leg 9b; `moor` moves later | Claude → Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-3 | Sessions: idle 30 min, absolute 12 h, Origin check on cookie writes | Claude → Dan | [frontend design](2026-12-03-frontend-design.md) |
| fe-4 | Look: A · Console (dense, monospace values, sidebar, draft bar), light and dark; theme follows OS with a toggle | Dan (theme toggle Claude's call) | [frontend design §5.2](2026-12-03-frontend-design.md#52-look-and-layout-look-settled-with-dan-2026-12-03) |
| fe-5 | Editing on full pages with a breadcrumb (not side panels) | Dan | [frontend design §5.2](2026-12-03-frontend-design.md#52-look-and-layout-look-settled-with-dan-2026-12-03) |
| fe-6 | Batch page and deploy confirmation page as mocked; no invented deploy progress | Dan | [frontend design §5.2](2026-12-03-frontend-design.md#52-look-and-layout-look-settled-with-dan-2026-12-03) |
| fe-7 | Batch results and stored batch changes carry the backend's per-step summaries; no user note | Dan | [frontend design §4.5](2026-12-03-frontend-design.md#45-batch-step-summaries-dan-2026-12-03-built-first-in-10b) |

## Leg 10a: backend for the web front end (2026-12-03)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 10a-1 | `Pipeline.Preview` shares `Apply`'s checks (one function); dry run cannot drift | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-2 | Dry run not refused while deploying; `test.reason: deployment_running` | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-3 | No-change dry run answers 200 `changed: false` and still runs dhcpd -t | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-4 | Session cookie 32 random bytes, SHA-256 stored; idle 30 min, absolute 12 h | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-5 | `TokenDelete` deletes the token's sessions in one transaction | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-6 | Audit rows carry `via` (bearer/session); migration 0007 | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-7 | Origin check on cookie writes and on login; origin from `r.TLS`/`r.Host` | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-8 | Every login refusal counted in the unauthenticated aggregate | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-9 | Static UI requests public, not audited; non-GET outside `/v1` is 405 | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-10 | `internal/webui/dist/` gitignored except the placeholder | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-12 | Non-Bearer `Authorization` falls through to the cookie | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-13 | Logout ends only the authenticating session; `files_failed` reason | Claude's call | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |
| 10a-D | No idempotency key on batches (`If-Match` gives at-most-once) | Dan | [leg-10a §7](leg-10a-frontend-backend.md#7-decision-log) |

## Leg 10b: front-end shell (2026-12-03)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 10b-1 | Placeholder outside `dist/`; `dist/` gitignored; image build fixed | Claude's call | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |
| 10b-2 | CSP allows SvelteKit's inline bootstrap by SHA-256; no inline styles | Claude's call | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |
| 10b-3 | Batch stored summary = step summaries joined `"; "` | Claude's call | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |
| 10b-4 | Spec gaps fixed in `openapi.json` with response-matching tests, never worked around in the UI | Claude's call | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |
| 10b-5 | Deploy now disabled until validate ok; lost answer reported, button locked | Claude's call | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |
| 10b-6 | Forms offer Apply to draft only until the batch page (10c) | Claude's call | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |
| 10b-D | Deploy to ns10 after 10c | Dan | [leg-10b §7](leg-10b-frontend-shell.md#7-decision-log) |

## Leg 10c: core regions and the batch page (2026-12-03)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 10c-1 | Queue holds `{method, path, body}` as sent alone; step text from the backend's summary | Claude's call | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |
| 10c-2 | Queue in `localStorage['mooring-batch']`, shape-filtered, synced across tabs; kept on a failed Stage | Claude's call | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |
| 10c-4 | Create forms are full pages (`/…/new`) | Claude's call | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |
| 10c-5 | Key secret write-only: empty = keep, never pre-filled | Claude's call | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |
| 10c-8 | Subnet key mirrors `model.SubnetKey`; pool keys from the answer | Claude's call | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |
| 10c-9 | No Add to batch for a body holding a secret | Claude's call | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |
| 10c-D | Continue 10c stacked on 10b; deploy after 10c | Dan | [leg-10c §7](leg-10c-frontend-regions.md#7-decision-log) |

## Entity ids (design 2026-12-04) and leg 13a

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| ids-D-1 | Every entity is identified by a synthetic primary key (master rule) | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-2 | Ids live in the database (each revision's model JSON) | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-3 | Every block with braces carries a `# mooring-id: <id>` tracking comment | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-4 | New ids come from a stateless server endpoint (`POST /v1/ids`) | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-5 | Ids unique across entities and carry their kind | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-6 | Id form `<kind>=<uuid>`, dashes in the uuid | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-7 | The marker is the first comment inside the braces, nowhere else | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-D-8 | The global scope has no id (`/v1/global`, `parent: "global"`) | Dan | [design §3](2026-12-04-entity-ids-design.md#3-decisions-dan-2026-12-04) |
| ids-opt | Options and statements stay addressed by name, contained in their entity | Dan | [leg-13a §7](leg-13a-entity-ids-model.md#7-decision-log) |
| 13a-1 | References stay names in the model; the API translates and cascades renames (13b) | Claude's call | [leg-13a §2](leg-13a-entity-ids-model.md#2-rulings-claudes-calls-made-while-planning) |
| 13a-2 | Profile re-key by subnet id in 13b | Claude's call | [leg-13a §2](leg-13a-entity-ids-model.md#2-rulings-claudes-calls-made-while-planning) |
| 13a-3 | Natural keys not scoped by parent | Claude's call | [leg-13a §2](leg-13a-entity-ids-model.md#2-rulings-claudes-calls-made-while-planning) |
| 13a-4 | Until 13b, API parents keep `group:<id>` with the new id form | Claude's call | [leg-13a §2](leg-13a-entity-ids-model.md#2-rulings-claudes-calls-made-while-planning) |
| 13a-5 | Old revisions decode with derived ids (parent id + natural key, legacy ids hashed); pinned by a golden test | Claude's call | [leg-13a §5](leg-13a-entity-ids-model.md#5-results-built-2026-12-04) |

## Leg 13b: the API and the web UI by id (2026-12-04/05)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 13b-1 | The web changes of design §5.8 move into 13b, per family | Claude's call | [leg-13b §2](leg-13b-entity-ids-api.md#2-rulings-claudes-calls-made-while-planning) |
| 13b-2 | A reservation's `subnet` is the subnet's id, with `subnet_label` for display | Claude's call | [leg-13b §2](leg-13b-entity-ids-api.md#2-rulings-claudes-calls-made-while-planning) |
| 13b-3 | Groups, classes, subclasses, shared networks and peers change API only | Claude's call | [leg-13b §2](leg-13b-entity-ids-api.md#2-rulings-claudes-calls-made-while-planning) |
| 13b-R | Build rulings R2-a..R7-f: host renames by id, summaries name ids, flat pools/subclasses, profile by subnet id (upgrade on read), create then edit in one batch, comment ids from id anchors, W-id-missing on drift | Claude's call | [leg-13b §7](leg-13b-entity-ids-api.md#7-decision-log) |
| 13b-permits | A pool's permits are objects (`members_of` class id + `class_name`, or `text`) | Dan | [leg-13b §7](leg-13b-entity-ids-api.md#7-decision-log) |
| 13b-deploy | Merge and deploy after Task 7 without asking; issues after | Dan | [leg-13b §7](leg-13b-entity-ids-api.md#7-decision-log) |
| 13b-#25 | A host's fixed addresses must lie in the network/netmask of the subnet it is declared in (`S-host-scope`, error); validate lists error findings | Dan | [leg-13b §7](leg-13b-entity-ids-api.md#7-decision-log) |
| 13b-review | Focused whole-branch review; fix all findings (#26–#32) | Dan | [leg-13b §7](leg-13b-entity-ids-api.md#7-decision-log) |
| 13b-fixes | Review-fix rulings A26, A27, B28 (#28 narrowed to compared companions), B31, C30, C29 | Claude's call | [leg-13b §7](leg-13b-entity-ids-api.md#7-decision-log) |

## Leg 9b: leases mirror and the free-address grid (2026-12-05)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 9b-pairs | Reservation pairs dropped (AdGuard Home mechanism instead); pair-era checks retired separately (B-103) | Dan | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |
| 9b-mirror | Full leases parse; leases table mirroring the file (future source of truth); per-binding identity; history with retention maintained by Mooring; inotify watch gated on dhcpd health; separate `mooring-leases` service in the same stack pushing whole snapshots through the API; on-demand read | Dan | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |
| 9b-grid | Two empty-cell states (pool-free, unassigned); click-to-reserve with the IP prefilled; static range allowed with a warning; pool cells never | Dan | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |
| 9b-1..9b-7 | No mockup round; grid layout and colours; `-scope leases`; task splits; grids /22 and smaller; `on` bodies as text | Claude's call | [leg-9b §2](leg-9b-leases-grid.md#2-rulings-claudes-calls-made-while-planning) |
| 9b-review | Heartbeat push and `L-stale` after 12 min; ready = marker or 60 s running; status read twice around the file read | Claude's call | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |
| 9b-deploy | Merge and deploy 9b, #33, reserve-device and #34 (each on Dan's go); leave ns10 pruning alone | Dan | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |
| 9b-reserve | Reserve device from a lease: MAC filled in, any free reservation-range address picked ([design](2026-12-05-reserve-from-lease.md)) | Dan | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |
| 9b-#34 | `server-duid` is file information shown on the drift page, not a finding; binary values in findings as hex | Dan | [leg-9b §7](leg-9b-leases-grid.md#7-decision-log) |

## Leg 14a: drift watch and drift-aware writes (2026-12-05)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 14-panel | Subnet ranges panel: all ranges in one panel, each row staged; Stage is a backend check (own values); overlap between ranges at batch test | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14-order | Drift watch (14a) built before the ranges panel (14b) | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14-A2 | Drift vs staging: overlap decided automatically by a trial merge; overlap stops the whole batch | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14-watch | Conf watcher in `mooring-api`; leases watcher stays in `mooring-leases`; inotify code shared (`filewatch`); safety poll kept, configurable by env | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14-sse | GUI notified by Server-Sent Events; the backend classifies | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14-R2 | Every draft change stored as an operation (key secrets included) and replayed; reconcile rebases | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14-unparseable | Unparseable live file refuses Stage, batch, Apply, reconcile; fixing it is out of scope | Dan | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-1..14a-5 | Package names; ops on `draft_changes`; error codes; leg branch from the design branch; SSE heartbeat 25 s | Claude's call | [leg-14a §2](leg-14a-drift-watch.md#2-rulings-claudes-calls-made-while-planning) |
| 14a-R1 | filewatch shares the inotify core (`Watch`); driftwatch uses `Run`/`Handler`; leasewatch keeps its loop via an adapter | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-R4 | Reconcile keeps 422 `live_unparseable`; batch/apply refuse 409 `live_unparseable` | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-R5 | Drift overlap judged at entity granularity (conservative: more stops, none missed) | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-R7 | An operation's entity = first `<kind>=<uuid>` path segment; `/v1/global…` = global scope; creates use their new id | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-R9 | Reconcile with a replayable draft keeps its change rows, re-pointed to the new head | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-R10 | Deploy-end hook becomes a base-change hook with a reason (deployment / reconcile) | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-R12 | Batch overlap errors use `operations[i]`, draft overlaps `draft[i]` | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-T7fix | Drift changes name every entity whose content changed (parents included), so pool range edits hit the pool | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |
| 14a-final | Stale drift record (base ≠ draft base) does not gate; mid-deploy check discarded; failed check retried on the next poll | Claude's call | [leg-14a §7](leg-14a-drift-watch.md#7-decision-log) |

## Leg 14b: the subnet ranges panel (2026-12-05)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 14b-scope | B-117 and B-112 join 14b; the Stage check goes behind every queue action of the web ("solved once and for all") | Dan | [leg-14b §7](leg-14b-ranges-panel.md#7-decision-log) |
| 14b-1..14b-7 | Stage endpoint `POST /v1/draft/batch/check` `{operations, step}`; edits only up to the step, no L3/profile checks; own-value codes; any step's refusal refuses Stage; profile rows stage one PUT with both ranges, pool rows the whole ranges list, replacing a queued step | Claude's call | [leg-14b §2](leg-14b-ranges-panel.md#2-rulings-claudes-calls-made-while-planning) |
| 14b-8 | Every Add to batch / Update step goes through Stage | Dan | [leg-14b §2](leg-14b-ranges-panel.md#2-rulings-claudes-calls-made-while-planning) |
| 14b-9..14b-13 | Rows show staged values; strip display-only; e2e ns10 per test stack; B-117 retry via `OnStart` bool; B-112 hint + `draft_overlap` | Claude's call | [leg-14b §2](leg-14b-ranges-panel.md#2-rulings-claudes-calls-made-while-planning) |
| 14b-R7 | Final review: fix I1 (panel loads all-or-nothing, load-time ETag), M1, M2, M5; M3/M4/M6/M7 to backlog (B-118..B-121) | Claude's call | [leg-14b §7](leg-14b-ranges-panel.md#7-decision-log) |
| 14b-deploy | Merge and deploy 14b (edf73bd) and #37 (010cfbc), each on Dan's go | Dan | [leg-14b §7](leg-14b-ranges-panel.md#7-decision-log) |
| 14b-#37 | `GET /v1/drift` says whether dhcpd loaded the live file: ctime vs isc-dhcpd StartedAt + 10 s grace (entrypoint chown); `dhcpd` SSE event after deploy/restore; band in the web; no restart button | Dan (ticket now) / Claude's call (rule, grace) | [leg-14b §7](leg-14b-ranges-panel.md#7-decision-log) |
| 14b-answers | Accept 010cfbc (edf73bd pruned on ns10); restart button wanted later (B-124); C3 message names subnet + addresses (B-125) | Dan | [leg-14b §7](leg-14b-ranges-panel.md#7-decision-log) |

## Leg 15a: config prep for the DNS lifecycle (2026-12-08/10)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 15a-1 | The three ns10 DNS-lifecycle findings are Warnings, never Errors | Claude's call | [leg-15a §2](leg-15a-config-prep.md#2-rulings-claudes-calls) |
| 15a-2 | B-116, B-121, B-125 move to 15b | Claude's call | [leg-15a §2](leg-15a-config-prep.md#2-rulings-claudes-calls) |
| 15a-3 | An expression `ddns-hostname` is read-only through the reservation field | Claude's call | [leg-15a §2](leg-15a-config-prep.md#2-rulings-claudes-calls) |
| 15a-R-a..R-j | `ddns_hostname`: text pulled out of `statements`; expression stays a statement; `null` = the name; `""` refused 422; rename follows only an exact equal value (changed by 24-1) | Claude's call | [leg-15a §7](leg-15a-config-prep.md#7-decision-log) |
| 15a-4 | An expression `ddns-hostname` in `statements` replaces the host's text one; kept for now to see in practice | Claude → Dan | [leg-15a §7](leg-15a-config-prep.md#7-decision-log) |
| 15a-5 | Object `ddns_hostname` is 400 `read_only` (corrects R-e's 422) | Claude's call | [leg-15a §7](leg-15a-config-prep.md#7-decision-log) |
| 15a-6 | Shared-network pools get `ns10-dyn-name-missing`; host check only with global DDNS on; inherited name silences the pool check (pools changed by 24-3, hosts by 24-4) | Claude's call | [leg-15a §7](leg-15a-config-prep.md#7-decision-log) |
| 15a-7 | Computed values: `S-computed-param` Warning per subnet, decided per host, only when the value matters | Claude's call | [leg-15a §7](leg-15a-config-prep.md#7-decision-log) |

## Leg 15b: event generator (2026-12-10)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 15b-0 | Split 15b into 15b-1 helper, 15b-2 API, 15b-3 web; sonnet builds, review per part | Dan | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-1 | The API subscribes over `/run/mooring/events.sock` in `helper-run`; replay after `seq`, then live | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-2 | Events use their own socket, not `helper.sock` | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-3 | Spool: JSON-lines segments in volume `helper-state`, 7 days or 100 000 events | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-4 | Cursor: `cursor.json`, written atomically | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-5 | Resume rule: what cannot be replayed becomes a `gap` event with a reason | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-6 | Event id `<RFC3339Nano>-<16 hex sha256>` | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-7 | Lines masked and cut to 512 bytes before they enter an event | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-8 | `run` supervises `serve` and `publish-events` (back-off 1 s to 60 s); healthcheck dials both sockets | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-9 | Event types per design §4.3; NAK and uid-duplicate lines are not events | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-10 | Tests use anonymised real ns10 log lines (`internal/dhcpevent/testdata/`) | Claude's call | [leg-15b §2](leg-15b-event-generator.md#2-rulings-claudes-calls-design-11-left-to-the-builder) |
| 15b-§7.4 | Missed Docker die: `dhcpd-died` built from Inspect, `from_inspect:true` | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.5 | Per-event `seq` gap check; gap reason `spool-reset` | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.6 | `events` idle stop: stderr summary, exit 0 | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.7 | No timer re-stream while dhcpd is stopped; wait for Docker's start event | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-11 | Events stored by publisher id (duplicates ignored); cursor = last seq > 0, same transaction; lines re-masked | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-12 | Event retention = `MOORING_LEASE_HISTORY_DAYS` | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-13 | API subscriber `internal/dhcpsub`, back-off 1–60 s, `MOORING_HELPER_EVENTS_SOCKET` | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-14 | Replayed events stored, not published live, do not move the gate | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-15 | dhcpd-ready gate: conditions and reasons; re-check only on events, deploy start/end, drift record, reconnect | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-16 | B-123: `stale` only after a stored `dhcpd-started`; no grace (state rule corrected by §7.12) | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-17 | `GET /v1/dhcp-events`, `/{id}`; SSE `dhcp-event`, `dhcpd-gate` | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-18 | Stored work queue moves to 15d | Claude → Dan | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-19 | B-124 restart button in 15b-3 (helper op + API + web) | Claude's call | [leg-15b §2b](leg-15b-event-generator.md#2b-rulings-for-15b-2-claudes-calls-plan-2026-12-10) |
| 15b-§7.10 | Subscriber connected on first line or 1 s grace; busy never connects | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.11 | Gate operations serialised | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.12 | `dhcpd.state` independent of drift; ctime error → unknown | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.13 | Gate requires dhcpd Ready | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-20 | Restart is a pipeline operation, exclusive with deployments, reuses helper restart + wait-ready | Claude's call | [leg-15b §2c](leg-15b-event-generator.md#2c-rulings-for-15b-3-claudes-calls-plan-2026-12-10-dan-write-plan-implement-it) |
| 15b-21 | `POST /v1/dhcpd/restart` answers (200, 502 not ready with problems, 409, 503, 504); audited; moor.sh `--go` | Claude's call | [leg-15b §2c](leg-15b-event-generator.md#2c-rulings-for-15b-3-claudes-calls-plan-2026-12-10-dan-write-plan-implement-it) |
| 15b-22 | Web: gate bands, restart behind a confirm, events page, DDNS band from live events | Claude's call | [leg-15b §2c](leg-15b-event-generator.md#2c-rulings-for-15b-3-claudes-calls-plan-2026-12-10-dan-write-plan-implement-it) |
| 15b-23 | Ranges panel reloads on drift and draft changes, deferred while staging (B-121) | Claude's call | [leg-15b §2c](leg-15b-event-generator.md#2c-rulings-for-15b-3-claudes-calls-plan-2026-12-10-dan-write-plan-implement-it) |
| 15b-§7.14 | Restart result kept in a store, shown once until dismissed | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.15 | Wait failure after restart is 502 with `restarted_at` | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |
| 15b-§7.16 | `Rearmed` reports success; failure retried by the poll | Claude's call | [leg-15b §7](leg-15b-event-generator.md#7-decision-log) |

## Leg 15c: change history (2026-12-10)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 15c-0 | Plan approved; build by sonnet subagents, review per task | Dan | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-1 | History entries from the previous and new applied models per Mooring id; field changes = `equiv.Diff` by longest anchor prefix | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-2 | Host snapshot = reservation view; others = masked item JSON | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-3 | Recorded only when a revision becomes applied (deploy, restore, reconcile); import, adopt, failed rows record nothing | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-4 | Actor = token id and `via` from the request context; `mooring` for automatic actions | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-5 | A failed history write never fails a deployment: ERROR log + problem line | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-6 | Restore-as-draft for hosts only; deleted re-created (same id, else new), changed gets before values | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-7 | Backfill of past applied changes on first start, reason "(backfill)" | Claude's call | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-8 | Retention 180 days, `MOORING_HISTORY_DAYS` 30..3650 | Dan | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-9 | `q` matches name, any IP or MAC; `by` absent = all | Dan | [leg-15c §2](leg-15c-change-history.md#2-rulings-claudes-calls-plan-2026-12-10) |
| 15c-R5 | Renamed or moved host gets field changes (diff of the two hosts under one name) | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R9 | A panicking history hook is a hook error, never a crash | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R10 | Backfill decided before serving; covers only changes before that moment | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R12 | `next` is "" at the end, as `/v1/dhcp-events` | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R13 | Restore never sends comments (reservation writes refuse them) | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R14 | Restore refuses masked values and unnameable block parents (`restore_unsupported`) | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R15 | Final whole-branch review on sonnet (CLAUDE.md) | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |
| 15c-R16 | Backfill computes only steps inside the retention window | Claude's call | [leg-15c §7](leg-15c-change-history.md#7-decision-log) |

## Leg 15d: DNS reconciliation (2026-12-11)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 15d-0 | Plan approved; build by sonnet subagents, review per task | Dan | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-1 | DNS writes start off (`MOORING_DNS_WRITES` off/on); off = report-only findings (on ns10 since 2026-12-11, 15d-R23) | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-2 | Owned records: Mooring removes only leftovers it owned; never-owned unmatched records are reported | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-3 | A and PTR only; DHCID/TXT ignored; SOA/NS never touched | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-4 | TTL = literal ddns-ttl, else min(default-lease-time/2, 3600) (dhcpd 4.4.3-P1) | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-5 | One A and one PTR per fixed address; untracked hosts reported (5 reasons) | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-6 | Dynamic leftovers removed after 60 min grace from ended_at; only records named dyn-<addr> | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-7 | Dynamic device on a reserved name: reservation records written back, MAC reported | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-8 | Prerequisite refused: re-read and re-plan once, then changed_meanwhile; never blind overwrite | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-9 | AXFR refused → per-name mode; prerequisites unsupported → unconditional + re-query | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-10 | Triggers: applied deployment, dhcpack/ddns events, lease end, start, daily (1–168 h) | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-11 | Stored job queue, merge per kind+target, back-off 1..60 min, rev keeps a trigger during a run | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-12 | History per DNS write: kind dns-a/dns-ptr, cause dns, by automatic/manual | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-13 | Channel: zone primary, port 53 (`MOORING_DNS_PORT` for tests), TSIG from the zone key; unsigned answers refused | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-14 | `mooring-api dns-probe`: read-only AXFR per zone, no record data or secret printed | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-15 | Notifications: DNS page, findings, SSE `dns`; generic list is 15e | Claude's call | [leg-15d §2](leg-15d-dns-reconciliation.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15d-R16 | Prerequisites = full RRset from the runner's current zone view (RFC 2136 §2.4.2) | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R17 | Reserved = every fixed address, tracked or not; no lease data → no dyn- removal | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R19 | Mass-removal guard: config with zero desired records removes nothing | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R22 | Merge and deploy with writes off | Dan | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R23 | DNS writes on; all zones use mooring-key; Technitium allows updates + AXFR from 172.20.0.0/16 with policy *.<zone> (supersedes 15d-1 "writes off") | Dan | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R24 | Zone 10.168.192.in-addr.arpa removed from the config (not needed) | Dan | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R25 | A full sweep forgets zones removed from the config: resolves their findings, drops status rows (#52) | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R26 | Host records only: glue, apex and _-label records give no finding and cannot be removed (#53; refines 15d-3) | Claude's call | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |
| 15d-R27 | Fixes #52/#53 merged and deployed (ns10 f61f08f) | Dan | [leg-15d §7](leg-15d-dns-reconciliation.md#7-decision-log) |

## Leg 15e: watches and lifecycle (2026-12-11)

| ID | Decision | Who | Where |
| --- | --- | --- | --- |
| 15e-0 | Plan approved; build by sonnet subagents, review per task | Dan | [leg-15e §7](leg-15e-watches-lifecycle.md#7-decision-log) |
| 15e-1 | Watch = {id, type, target_kind, target, notify}; synthetic id, no names in URIs | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-3 | Last seen = DHCPACK for a host's fixed address | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-4 | Watched-time clock: outages (gate closed, gap, Mooring down) never count toward age | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-5 | States active / stale / not_tracked / never_seen | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-7 | Stale (14 d) → excluded from DNS desired, records removed by the 15d runner | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-8 | Automatic deletion after 90 d by automatic deployment, off by default, with guard | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-9 | New reservations tracked automatically; one-time seeding of all | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-10 | Lifecycle settings API with ETag, dry run and effect | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-13 | Stored notification list, SSE `notification`, bell in the header | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-14 | History cause `lifecycle`, by automatic, actor mooring | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-16 | Stale brake: > half of tracked and > 3 newly stale in one pass → hold all, notify | Claude's call | [leg-15e §2](leg-15e-watches-lifecycle.md#2-rulings-claudes-calls-plan-2026-12-11) |
| 15e-F1 | Outage evidence read before the start-time prune; outages kept while they affect a host | Claude's call | [leg-15e §7](leg-15e-watches-lifecycle.md#7-decision-log) |
| 15e-F2 | Failed outage write holds the engine (`lifecycle-held`) until restart | Claude's call | [leg-15e §7](leg-15e-watches-lifecycle.md#7-decision-log) |
| 15e-F3 | Stale/active transitions write history entries | Claude's call | [leg-15e §7](leg-15e-watches-lifecycle.md#7-decision-log) |
| 15e-M | Merge (fix wave first); deploy needs a separate go | Dan | [leg-15e §7](leg-15e-watches-lifecycle.md#7-decision-log) |
| 15e-D | Deployed on ns10 (f9aee6b, 2026-12-12); deletion off | Dan | [leg-15e §7](leg-15e-watches-lifecycle.md#7-decision-log) |

## Leg 16a: retire the pair-era ns10 checks (2026-12-12)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 16a-1 | Retire `ns10-pair`, `ns10-twin-alone` and `ns10-dns` (both kinds) completely; B-073 closes with them | Dan | [leg-16a §7](leg-16a-retire-pair-checks.md#7-decision-log) |
| 16a-2 | Remove the helpers only they used; old test cases stay, expecting no finding | Claude's call | [leg-16a §7](leg-16a-retire-pair-checks.md#7-decision-log) |
| 16a-D | Merged (PR #63) and deployed on ns10 (d5ea554) | Dan | [leg-16a §7](leg-16a-retire-pair-checks.md#7-decision-log) |

## Leg 16b: no status polling in mooring-leases (2026-12-12)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 16b-1 | The API triggers `mooring-leases` reads on gate opening and `dhcpd-started`; no direct subscription to the helper's events socket | Dan | [leg-16b §7](leg-16b-leases-no-polling.md#7-decision-log) |
| 16b-2 | Keep the 5-min safety net and its L-stale heartbeat | Dan | [leg-16b §7](leg-16b-leases-no-polling.md#7-decision-log) |
| 16b-3 | Nudge on every `dhcpd-started`, even with the gate closed; `LeasesWait` as timeout; watcher's start-loop detection dropped | Claude's call | [leg-16b §7](leg-16b-leases-no-polling.md#7-decision-log) |
| 16b-4 | Log each helper outage and its recovery; review minors 2, 3, 5 deferred (B-163–B-165) | Claude's call | [leg-16b §7](leg-16b-leases-no-polling.md#7-decision-log) |
| 16b-D | Merged (PR #65) and deployed on ns10 (09f9e43) | Dan | [leg-16b §7](leg-16b-leases-no-polling.md#7-decision-log) |

## Leg 17b: entity pages, typed options and statements (2026-12-12)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 17b-1 | Statements carry `name`/`value`, options `items`; both forms may be sent and must agree (else 400 `invalid_value`); the backend joins | Claude's call | [leg-17b §5](leg-17b-entity-pages.md#5-decision-log) |
| 17b-13 | Global's "As text" tab replaced by "Other" until a backend rendering exists (17e) | Claude's call | [leg-17b §5](leg-17b-entity-pages.md#5-decision-log) |
| 17b-S | Entity tab rows are a navigation named "Sections" | Claude's call | [leg-17b §5](leg-17b-entity-pages.md#5-decision-log) |
| 17b-E | Options set by an expression flagged `expression`, edited as text; `value` without `name` is a 400 | Claude's call | [leg-17b §5](leg-17b-entity-pages.md#5-decision-log) |
| 17b-G | `scripts/gate.sh` keeps go test's default timeout; callers pass `GOFLAGS=-timeout=40m` | Dan | [leg-17b §5](leg-17b-entity-pages.md#5-decision-log) |
| 17b-D | Merged (PR #78) and deployed on ns10 (4bbb93d) | Dan | [leg-17b §5](leg-17b-entity-pages.md#5-decision-log) |

## Leg 17c2: Mooring options, host values, Account (2026-12-17)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 17c2-R1 | Mooring's own tunables in one stored row (first set of design §4.5), new ranges as in ruling 1 | Claude → Dan | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |
| 17c2-R2 | Ready settle and the other settings of separate processes wait for the second set | Claude → Dan | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |
| 17c2-R4 | Unset settings are seeded from `MOORING_*`; once saved, the saved value wins and a differing variable is logged as ignored; out-of-range variables clamped with a WARN | Claude's call | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |
| 17c2-R6 | Saved values take effect without restart: read at use, timed loops reset by `OnMooringSettings` hooks (no polling); `dns_writes` editable in the UI behind a dry run and a confirmation | Claude → Dan | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |
| 17c2-R7 | Host values and tokens are read-only in the UI; tokens are still created and deleted with `mooring-api token …` | Claude's call | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |
| 17c2-9 | A settings PATCH that changes nothing stores nothing; the UI refuses an emptied number field | Claude's call | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |
| 17c2-D | Merged (PR #85) and deployed on ns10 (526ca63) | Dan | [leg-17c2 §7](leg-17c2-mooring-options.md#7-decision-log) |

## Leg 18a: deletion safety (2026-12-17)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 18a-1 | N4 split into 18a (deletion safety, before the first deletion ~2026-12-27) and 18b (minors); deletion stays on, 15 days | Dan | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R1 | A lifecycle settings PATCH that changes nothing stores nothing (same ETag, no history, notification or event) | Claude's call | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R2 | The lifecycle engine starts after the watch record is read, and makes no pass before `LifecycleStart` | Claude's call | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R3/R6 | Shutdown and a draft ETag race are not deletion failures; the race is reported by `lifecycle-delete-waiting` | Claude's call | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R4 | One refused host does not fail the batch: per-host fallback, one draft change per host, refused hosts listed | Claude → Dan | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R5 | A staged deletion is stored (`lifecycle_staged`) and survives a restart; deployed only if every staged host is still due, else the draft is reset | Claude's call | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R8 | Old outages merged per UTC month at prune (fail-safe: only adds unwatched time). Superseded by 18b-6 (gaps under a day, daily) | Claude's call | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-R9 | A lost ACK (model unreadable or last-seen write failed) holds automatic deletion until a restart | Claude → Dan (Dan: until restart, not 24 h) | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-D | Merged (PR #90) and deployed on ns10 (eef73d1) | Dan | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |
| 18a-7 | The first automatic deletion (17 never-seen reservations, 2026-12-27) runs as designed | Dan | [leg-18a §7](leg-18a-deletion-safety.md#7-decision-log) |

## Leg 17d: operations and monitoring (2026-12-18)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 17d-go | 17d, 17e and 18b planned, built, merged and deployed without further questions | Dan | [leg-17d §2](leg-17d-operations-monitoring.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17d-1 | Deploy, restore and restart answer 202 only with `Prefer: respond-async`; refusals stay synchronous | Claude's call | [leg-17d §2](leg-17d-operations-monitoring.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17d-4 | Deploy steps reported through `OnStep` and SSE `deploy-step`; the result event carries the blocking answer's body | Claude's call | [leg-17d §2](leg-17d-operations-monitoring.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17d-8 | Raw dhcpd log: helper ring + `op: log`, API ring, SSE `log-line` (lossy), `GET /v1/log` | Claude's call | [leg-17d §2](leg-17d-operations-monitoring.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17d-10 | `GET /v1/instance`: PTR of the server identifier, else the label from `MOORING_TLS_HOSTS` | Claude's call | [leg-17d §2](leg-17d-operations-monitoring.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17d-proc | Implementer and fix work on sonnet subagents; the Opus controller only verifies | Dan | [leg-17d §2](leg-17d-operations-monitoring.md#2-rulings-claudes-calls-open-to-dans-correction) |

## Leg 17e: export and clean-up (2026-12-18)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 17e-1 | Export of 11 lists as CSV, the config lists also as dhcpd.conf blocks from the revision the list read; secrets masked | Claude's call | [leg-17e §2](leg-17e-export-cleanup.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17e-4 | Leases debounce and safety net become Mooring options, handed to mooring-leases in the push answer | Claude's call | [leg-17e §2](leg-17e-export-cleanup.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17e-5 | Operations and Monitoring pages under their area URLs; old URLs 307 | Claude's call | [leg-17e §2](leg-17e-export-cleanup.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 17e-6 | Bare `/v1` answers 410 `api_moved`; `MOORING_LEGACY_V1=1` keeps it for one rollback | Claude's call | [leg-17e §2](leg-17e-export-cleanup.md#2-rulings-claudes-calls-open-to-dans-correction) |

## Leg 18b: lifecycle and DNS minors (2026-12-18)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 18b-1 | `ip-mac-mismatch` at most once per host and MAC per 24 h (in memory) | Claude's call | [leg-18b §2](leg-18b-lifecycle-minors.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 18b-2 | Host watches also match on the host's MAC (not client-id hosts) | Claude's call | [leg-18b §2](leg-18b-lifecycle-minors.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 18b-4 | Daily notices keyed (sorted ids): a different failure is reported the same day | Claude's call | [leg-18b §2](leg-18b-lifecycle-minors.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 18b-5 | The waiting notice names the pending deletions (due hosts missing from the draft head) | Claude's call | [leg-18b §2](leg-18b-lifecycle-minors.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 18b-6 | Retention runs from the engine once a day; outages merge only across gaps under a day | Claude's call | [leg-18b §2](leg-18b-lifecycle-minors.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 18b-7 | Kept and dropped 15d/15e minors as listed in the notes | Claude's call | [leg-18b §2](leg-18b-lifecycle-minors.md#2-rulings-claudes-calls-open-to-dans-correction) |

## Leg 19: session event stream (2026-12-18)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 19-1 | Logout is a signal: in-memory `streamSet` ends the session's streams at once | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-2 | Register the stream, then re-check authentication (no stream slips past logout) | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-3 | Expiry and token deletion are checked at the existing 25 s heartbeat, without touching the session | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-4 | Fail closed on a store error at the heartbeat (stream ends, browser reconnects) | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-5 | One terminal `session-ended` event with reason `logout` or `invalid`; bearer streams get `invalid` | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-6 | Web closes its own `EventSource`, then routes: logout to `/login?next=`, otherwise the login overlay | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-7 | Web: a fatal stream error asks `GET /v1/session`; only a 401 reports expiry (B-180 for 5xx) | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-8 | Web: the stream follows the login overlay (closed while up, reopened after login) | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 19-9 | E2E: one subtest, logout through the proxy ends the stream with `session-ended` | Claude's call | [leg-19 §3](leg-19-session-event-stream.md#3-rulings-claudes-calls-open-to-dans-correction) |

## Leg 20: event pipeline reliability (2026-12-18)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 20-1 | Split 20a/20b; the issue fixes #77, #96, #97 on their own `fix/` branches, merged first | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-2 | Spool epoch: UUIDv7 in an `epoch` file, new on a recreated, quarantined or lost spool | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-3 | Epoch in the protocol: optional request `epoch`, hello line, `spool-reset` on mismatch | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-4 | API cursor is (epoch, after): migration 0018, moved in the same transaction as each stored event | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-5 | A corrupt cursor is renamed to `cursor.json.corrupt` and reported as gap `cursor-corrupt` | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-6 | A corrupt spool is quarantined to `spool.corrupt` and reported as gap `spool-corrupt` | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-7 | Helper health = Docker reachable: `Inspect` timeout 30 s, stuck after 2 min, computed on demand (no timer) | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-8 | Health travels on the hello, heartbeats and a new `health` op; healthcheck uses it; the API closes the gate as `events-unavailable` | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-9 | One `container-recreated` gap for a recreated container | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-10 | #77: the test deadline starts when the producer has finished appending | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-11 | #97: `edited-while-stopped` lasts for the whole dhcpd run | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-12 | #96: the expected mount set gains `helper-state` | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-13 | Unit tests, not e2e, for 20b; upgrade path proven by the ns10 post-deploy check | Claude's call | [leg-20 §3](leg-20-event-pipeline-reliability.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 20-14 | Plan review fixes applied (opus reviewer) | Claude's call | [leg-20 §9](leg-20-event-pipeline-reliability.md#9-decision-log) |
| 20-15 | Fix round 1: emptied spool gets a new epoch; recreate replay starts 1 s early | Claude's call | [leg-20 §9](leg-20-event-pipeline-reliability.md#9-decision-log) |

## Leg 21: event and history edges (2026-12-18/22)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 21-3 | Retention never deletes the newest `dhcpd-started` event | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-4 | History gaps are recorded in `history_gaps`, not reconstructed; no dismissal, pruned with the history | Claude → Dan, 2026-12-18 | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-5 | An applied deployment or reconcile without a history entry gets a `not-recorded` gap at start; over-reporting is accepted | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-7 | A restore says that comments are not brought back (`not_restored`); no comment restore | Claude → Dan, 2026-12-18 | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-10 | Spool damage found while streaming: the publisher stops, moves the spool aside and restarts | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-12 | The helper answers `health` even over its connection cap | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-14 | A late streamed die that matches an inspect-built one within 2 s is dropped, at most once | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-17 | After a store failure the gate opens only once a store write succeeds; new gate reason `not-ready` | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-23 | A slow browser misses live DHCP events and is told once (`dhcp-events-missed`), instead of losing the stream; 64 buffer places stay free for normal events | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-24 | A restart has its own gate reason `restarting`; drift put back during it resolves as `edit-back` | Claude's call | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-25 | dhcpd prints a client name raw in DDNS lines, so a newline can forge a log line; the defence is Dan's choice (B-187) | open (Dan) | [leg-21 §3](leg-21-event-history-edges.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 21-Q1 | No events for DHCPNAK or uid-duplicate lines (B-138 dropped) | Dan, 2026-12-18 | [leg-21 §6](leg-21-event-history-edges.md#6-open-questions-for-dan-left-out-of-the-build) |
| 21-Q4 | No periodic Docker query for a wedged follower; B-181 stays open | Dan, 2026-12-18 | [leg-21 §6](leg-21-event-history-edges.md#6-open-questions-for-dan-left-out-of-the-build) |

## Leg 22: UI polish (2026-12-21/22)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 22-3 | The event stream reconnects by itself, bounded, when the browser has given up | Claude's call | [leg-22 §3](leg-22-ui-polish.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 22-12 | Key secrets in the batch live only in the browser tab's memory, never in localStorage | Claude → Dan, 2026-12-21 | [leg-22 §4](leg-22-ui-polish.md#4-dans-decisions-2026-12-21) |
| 22-13 | Findings of a batch name their step (`step`, 0-based) | Claude's call | [leg-22 §3](leg-22-ui-polish.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 22-18 | Blocks are edited as text: expressions and body lines are sent as `{"text": …}` | Claude's call | [leg-22 §3](leg-22-ui-polish.md#3-rulings-claudes-calls-open-to-dans-correction) |
| 22-24 | A GET without an answer is a problem of status 0 for every caller; only a 401 leads to the login page | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |
| 22-25 | A list whose read failed says "Could not be read.", never "none" | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |
| 22-33 | Block writes use the ETag of the read the form was filled from | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |
| 22-34 | A changed list of branches is sent whole and in full | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |
| 22-35 | One block form open at a time; after a write all blocks are read again | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |
| 22-36 | Steps on a block are grouped under that block on the Batch page | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |
| 22-37 | A change that would re-aim a queued nested block is refused, not rewritten | Claude's call | [leg-22 §9](leg-22-ui-polish.md#9-results) |

## Leg 23: API refactor (2026-12-22)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 23-2 | Stage checks in the order If-Match, request, planning, base ids, edits, drift gate; with a drift overlap and a taken id it may name another reason than the batch test, both refuse | Claude's call | [leg-23 §3](leg-23-api-refactor.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 23-3 | `internal/unixsock` holds the one socket helper | Claude's call | [leg-23 §3](leg-23-api-refactor.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 23-4 | `planBatch` takes decoded operations; the body is decoded once | Claude's call | [leg-23 §3](leg-23-api-refactor.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 23-5 | A permanent test: every write route refuses a name with `invalid_id` | Claude's call | [leg-23 §7](leg-23-api-refactor.md#7-decision-log) |
| 23-7 | Tests name entities as `{kind:key}` through a strict lookup; the fixture translates nothing | Claude's call | [leg-23 §7](leg-23-api-refactor.md#7-decision-log) |
| 23-Q1 | Plan of 23b and 23c, with merges and the deploy, approved | Dan, 2026-12-22 | [leg-23 §7](leg-23-api-refactor.md#7-decision-log) |

## Leg 24: conf and semantics edges (2026-12-22)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 24-1 | A DNS name equal to the old name ignoring case follows a rename (changes 15a-R-a..R-j's exact match); replaced by res-1 | Claude's call | [leg-24 §3](leg-24-conf-edges.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 24-2 | A literal gate that turns DDNS off decides before a computed one | Claude's call | [leg-24 §3](leg-24-conf-edges.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 24-3 | Every pool, shared-network ones too, is judged by its effective values (replaces 15a-6 for pools) | Claude's call | [leg-24 §3](leg-24-conf-edges.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 24-4 | No host warning when dhcpd would not register the host; computed or conditional gates count as possibly on | Claude's call | [leg-24 §7](leg-24-conf-edges.md#7-decision-log) |
| 24-5 | `Effective(pool)` is right: B-126 closed; its limits are B-191 | Claude's call | [leg-24 §3](leg-24-conf-edges.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 24-6 | The loaded file's SHA-256 is kept in the `dhcpd-started` event; without it the state stays `stale` when in doubt | Claude's call | [leg-24 §7](leg-24-conf-edges.md#7-decision-log) |
| 24-7 | 422 `set_by_expression` for `ddns_hostname` on an expression host; `wrong_kind` keeps its two uses | Claude's call | [leg-24 §3](leg-24-conf-edges.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 24-8 | B-100 dropped | Claude's call | [leg-24 §3](leg-24-conf-edges.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 24-Q1 | Plan, merges and the deploy approved | Dan, 2026-12-22 | [leg-24 §7](leg-24-conf-edges.md#7-decision-log) |
| 24-Q2 | Automatic deletion of stale reservations must not be enabled; `delete_enabled` turned off on ns10 | Dan, 2026-12-22 | [leg-24 §7](leg-24-conf-edges.md#7-decision-log) |
| ui-1 | A screen is reached from one menu only: a tab opens a page of its own area. DHCP server settings live in DHCP config › Global settings; Settings holds Mooring and Account | Dan, 2026-12-23 | [UI redesign §2](2026-12-12-ui-redesign-design.md#2-decisions-from-the-session) |
| res-1 | A reservation's fields are edited independently: renaming never changes the DNS hostname (replaces 24-1 and the rename part of 15a-R-a..R-j and #6 of the DNS lifecycle design) | Dan, 2026-12-23 | [issue #198](https://github.com/oraclepython/mooring/issues/198) |
| 25-1 | `Call` reads the helper's answer after a failed write; the helper goes on refusing before it reads | Claude's call | [leg-25 §3](leg-25-small-minors.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 25-2 | Optional `branch_text` on a nested block create; 409 `branch_changed` when the branch at that position has another text | Claude's call | [leg-25 §3](leg-25-small-minors.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 25-3 | After a panic the deployment's status is read back from the store | Claude's call | [leg-25 §3](leg-25-small-minors.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 25-5 | Expired sessions are deleted at start and at the audit sweep, whatever the retention | Claude's call | [leg-25 §3](leg-25-small-minors.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 25-6 | Drift events follow `audit_retention_days`; the newest always stays; record and resolve are one transaction | Claude's call | [leg-25 §3](leg-25-small-minors.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 25-8 | `moor.sh` needs `--go` for the DNS sweep and removal, settings PATCHes that are no dry run, and writes with an encoded path | Claude's call | [leg-25 §7](leg-25-small-minors.md#7-decision-log) |
| 25-9 | Eleven leftovers closed without code | Claude's call | [leg-25 §3](leg-25-small-minors.md#3-decisions-claudes-calls-open-to-dans-correction) |
| 25-Q1 | Plan, PRs, merges and the deploy approved | Dan, 2026-12-23 | [leg-25 §7](leg-25-small-minors.md#7-decision-log) |

## Leg 26: helper progress signal (2026-12-23/24)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 26-1 | The two streams check each other, plus a quiet limit of 30 minutes, on by default: a named exception to the no-polling rule | Dan, 2026-12-23 | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |
| 26-2 | Plan, merge and ns10 deployment approved | Dan, 2026-12-24 | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |
| 26-3 | A silent reopened stream is judged only after a bounded read without following; an emptied log is healthy | Claude → Dan | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |
| 26-4 | No `stream-hung` for the old lines of a recreated container | Claude's call | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |
| 26-5 | A hang is proven only by something more than 2 s older than the moment the old stream was closed | Claude's call | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |
| 26-6 | 2 s of grace before "stuck", since a false one closes the gate | Claude's call | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |
| 26-7 | The quiet period is 300 to 86400 s | Claude → Dan | [leg-26 §10](leg-26-helper-progress-signal.md#10-decision-log) |

## Leg 27: deployments pages, preserved copies, retention (2026-12-24)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 27-1 | Deployments older than 30 days go, the current one and 10 before it stay; after 6 months all go, with no minimum | Dan, 2026-12-24 | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-2 | A removal is the record and both backup files; a preserved copy is outside every rule | Dan, 2026-12-24 | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-3 | Clean up now obeys the saved rules | Dan, 2026-12-24 | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-4 | Plan, merges and ns10 deployments of the three slices approved | Dan, 2026-12-24 | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-5 | A clean-up holds deployments and edits only when something is due | Claude's call | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-6 | Nothing is removed while a deployment is recorded later than the clock; notified once a day | Claude's call | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-7 | Backups of an interrupted deployment are found by their name and go with its record | Claude's call | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-8 | Dates read "30 Dec 2026, 08:07:05 EST": 24-hour, padded, timezone always shown, sorted by the moment; stored in UTC | Dan, 2026-12-24 | [leg-27 §2](leg-27-deployment-retention.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 27-9 | Automatic clean-ups keep the current deployment and the `deployment_keep` (default 10) before it past the hard limit too (corrects 27-1) | Dan, 2026-12-24 | [B-200](../01.legs-backlog/B-200-clean-up-with-a-clock-far-ahead.md) |
| 27-10 | Clean up now keeps no minimum past the hard limit | Claude's call | [B-200](../01.legs-backlog/B-200-clean-up-with-a-clock-far-ahead.md) |
| 27-11 | Saving the retention rules removes nothing; the automatic clean-ups and Clean up now do | Dan, 2026-12-25 | [design §3](2026-12-24-deployment-retention-design.md#3-retention-dans-numbers) |

## Leg 28: deployment details (2026-12-24)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 28-1 | A deployment shows two differences: what it changed (first) and what restoring it would change, against the live file now | Dan, 2026-12-24 | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 28-2 | Like a git diff, one column, the changed part inside a line marked | Dan, 2026-12-24 | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 28-3 | Restore on the title line, on every tab; off with the reason unless the deployment was applied | Dan, 2026-12-24 | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 28-4 | The path leads back to the same page, size and filter of the list | Dan, 2026-12-24 | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 28-5 | "Before" is the deployment's own backup, not the previous row's file | Claude's call | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 28-6 | A broken live file is masked by a wider rule, and every known key is masked everywhere | Claude's call | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |
| 28-7 | Merge and ns10 deployment approved with the plan | Dan, 2026-12-24 | [leg-28 §2](leg-28-deployment-details.md#2-rulings-claudes-calls-open-to-dans-correction) |

## Leg 29: durable operations (2026-12-24)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| 29-1 | DBOS is Mooring's engine for work with several steps, its tables in `mooring.db`; its own polling is accepted | Dan, 2026-12-24 | [design §7](2026-12-24-durable-operations-design.md#7-engine-dbos) |
| 29-2 | Batches are the first to use DBOS; the Go DHCP server is a larger, later plan | Dan, 2026-12-24 | [design §10](2026-12-24-durable-operations-design.md#10-slices) |
| 29-3 | A batch stays all or nothing: one workflow with one database step; never applied later by itself | Claude → Dan | [leg-29 §2](leg-29-durable-batches.md#2-rulings-claudes-calls-approved-with-the-plan) |
| 29-4 | `Idempotency-Key`: the first answer again for 24 hours; another body is 422; a refusal is not remembered | Claude → Dan | [leg-29 §2](leg-29-durable-batches.md#2-rulings-claudes-calls-approved-with-the-plan) |
| 29-5 | DBOS holds ids and hashes only, never a batch's body | Claude → Dan | [leg-29 §2](leg-29-durable-batches.md#2-rulings-claudes-calls-approved-with-the-plan) |
| 29-6 | A batch is answered at its commit; refused, and never applied later, when its save cannot begin within 10 s | Claude's call | [leg-29 §3](leg-29-durable-batches.md#3-results) |
| 29-7 | A repeated answer for an older draft keeps the steps in the web queue | Claude's call | [leg-29 §3](leg-29-durable-batches.md#3-results) |
| 30-1 | Slice C, then slice E, on DBOS; slice D not named | Dan | [leg-30 §2](leg-30-dns-records.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 30-2 | A host going stale or active again is one operation: save, wait for its DNS jobs, record the true outcome; the DNS job queue stays | Claude's call | [leg-30 §2](leg-30-dns-records.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 30-5 | Restore is judged by the records the applied configuration wants at that moment; none wanted is said, without a notification | Claude's call | [leg-30 §2](leg-30-dns-records.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 30-6 | A new change of state cancels the running operation in the same transaction | Claude's call | [leg-30 §2](leg-30-dns-records.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 30-261 | A host tracked anew counts as active again; the engine, not the tracking, clears the stale mark (#261) | Claude's call | [leg-30 §2](leg-30-dns-records.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 31-1 | A change set needs an empty draft; it is a batch, a deployment and the DNS follow-up in one operation | Claude's call | [leg-31 §2](leg-31-change-sets.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 31-4 | Mooring never starts a deployment because it came back up: a change set left open needs a person's answer | Claude's call | [leg-31 §2](leg-31-change-sets.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 31-8 | Answers: deploy or discard when nothing was deployed, acknowledge after an interrupted deployment | Claude's call | [leg-31 §2](leg-31-change-sets.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 31-9 | An open question closes by itself when the draft is deployed or discarded; an interrupted deployment only by a later good one or a person | Claude's call | [leg-31 §2](leg-31-change-sets.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 31-12 | Web: Operations > Activity lists batches, DNS record work and change sets; no new menu | Claude's call | [leg-31 §2](leg-31-change-sets.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 31-266 | A stop waits for every running deployment, also one without an open request (#266) | Claude's call | [leg-31 §2](leg-31-change-sets.md#2-rulings-claudes-calls-under-dans-advance-approval) |
| 32-1 | Slice D: deployments and restores on DBOS, with the merge and the ns10 upgrade | Dan, 2026-12-25 | [leg-32 §2](leg-32-deployments.md#2-rulings-claudes-calls-approved-with-the-plan-19-to-23-refined-at-the-start-of-the-build) |
| 32-4 | Mooring never replaces the live file or restarts dhcpd because it came back up: it looks, records, or asks | Claude → Dan | [leg-32 §2](leg-32-deployments.md#2-rulings-claudes-calls-approved-with-the-plan-19-to-23-refined-at-the-start-of-the-build) |
| 32-24 | An open deployment that newer work has overtaken closes as cancelled, without a look or a question | Claude's call | [leg-32 §2](leg-32-deployments.md#2-rulings-claudes-calls-approved-with-the-plan-19-to-23-refined-at-the-start-of-the-build) |
| 32-25 | While a question is open the dhcpd gate is closed: DNS jobs and the lifecycle clock wait | Claude's call | [leg-32 §2](leg-32-deployments.md#2-rulings-claudes-calls-approved-with-the-plan-19-to-23-refined-at-the-start-of-the-build) |
| 32-26 | Both answers look first; an answer that comes during a look waits for it | Claude's call | [leg-32 §2](leg-32-deployments.md#2-rulings-claudes-calls-approved-with-the-plan-19-to-23-refined-at-the-start-of-the-build) |
| 33-1 | The DBOS status view only reads: `GET /v1/engine`, nothing is resumed, cancelled or deleted | Claude → Dan | [leg-33 §2](leg-33-dbos-status.md#2-rulings-claudes-calls-approved-with-the-plan-unless-marked) |
| 33-3 | A failed workflow is no problem by itself (a refused batch leaves one); only when its operation still runs | Claude's call | [leg-33 §2](leg-33-dbos-status.md#2-rulings-claudes-calls-approved-with-the-plan-unless-marked) |
| 33-6 | A problem counts only when a second comparison right after finds it too | Claude's call | [leg-33 §2](leg-33-dbos-status.md#2-rulings-claudes-calls-approved-with-the-plan-unless-marked) |
| 33-9 | One check two minutes after a start notifies of leftovers, not again for the same | Claude → Dan | [leg-33 §2](leg-33-dbos-status.md#2-rulings-claudes-calls-approved-with-the-plan-unless-marked) |
| 34-1 | Lists page by `offset`; cursors stay in the API; both together answer 400 | Claude → Dan | [leg-34 §3](leg-34-pagination.md#3-rulings-dan-approved-the-design-the-details-are-claudes-calls) |
| 34-2 | One helper (`pagedList`) for every list kept in the address; lists inside another page are not in the address | Claude's call | [leg-34 §3](leg-34-pagination.md#3-rulings-dan-approved-the-design-the-details-are-claudes-calls) |
| 34-5 | Live lists: page 1 takes new rows, later pages stand still and count them | Claude → Dan | [leg-34 §3](leg-34-pagination.md#3-rulings-dan-approved-the-design-the-details-are-claudes-calls) |

## Tracking and process (2026-12-11/12)

| ID | Decision | Who | Link |
| --- | --- | --- | --- |
| proc-1 | Documentation-only PRs are opened and merged without asking | Dan, 2026-12-11 | [CLAUDE.md](../../CLAUDE.md) |
| proc-2 | Three tracking pages: backlog = all planned work with an approximate timeline; legs index = now and next (read first); legs-done = merged **and** deployed (never-shipping work: merged) | Dan, 2026-12-11/12 | [legs index](../legs-index.md) |
| proc-3 | One file per tracked item (`docs/01.legs-backlog/`, `02.legs-index/`, `03.legs-done/`); the three pages are indexes in `docs/` | Dan, 2026-12-12 | [legs index](../legs-index.md) |
| proc-4 | `scripts/check-tracking.py` checks indexes against item files; the gate's first step | Claude → Dan (merged PR #69) | [backlog](../backlog.md) |
| proc-5 | Tracking records are approved automatically and kept current between checkpoints; leg starts, plans, code merges and ns10 still need Dan | Dan, 2026-12-12 | [CLAUDE.md](../../CLAUDE.md) |
| proc-6 | B-057 (leg-11 cut-over note) planned as a distant leg (timeline N10), not now | Dan, 2026-12-12 | [backlog](../backlog.md#timeline) |
