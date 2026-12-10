# Mooring backlog

Parked ideas, deferred items and cross-cutting open questions that do not
belong to the current leg. One entry per idea. The leg notes in
`docs/design/` stay the source of truth for what was decided; this file only
tracks what is still loose (and, for history, what was loose and has since been
closed). Decisions are indexed in
[`docs/design/decisions-index.md`](design/decisions-index.md).

Status values: **open** (action pending), **parked**, **promoted to leg-NN**,
**done in leg-NN** (or "done", with a date), **dropped**. Last swept
2026-12-10 (also legs 15a, 15b-1 and 15b-2; legs 14a and 14b; also legs 9b, 10a, 10b, 10c, 13a, 13b and issues #13–#32), against leg notes 01 to 08c, 09a and 12, leg 7b's results and the
architecture doc (§11, §13, §15). 7b's, 12's and 9a's carries are swept.

## API

| ID | Title | Context | Source | Status |
| --- | --- | --- | --- | --- |
| B-001 | Class match expressions as JSON trees | 7b gave blocks and statements expression trees; class `match`/`spawn with` expressions stay text-only (7a form). Skipped by Dan 2026-12-01 (7b Task 5). | session 2026-12-01; leg-07b §1 | parked |
| B-002 | Parse every statement after custom option definitions | In 7a only class match expressions are parsed after the model's option definitions; a statement whose expression names a custom option is likely refused at the write (untested). 7b decision 2 covers body statements and functions, not this; check once 7b results are written. | leg-07a §6 | done in leg-12 (verified; no fix, leg-12 §7.2) |
| B-003 | Malformed subnet keys give 404 | Open minor from 6b. | leg-06b §6 | done in leg-12 (400 `invalid_key`) |
| B-004 | Custom definition that redefines a built-in option name | Still parsed against the built-in format; loud (422 or 500), never silent. | leg-06b §6 | parked (Dan, leg 12: already loud) |
| B-005 | `lateOptions.resolve` writes into a shared placeholder pointer | Insert a copy per edit run. | leg-06b §6 | dropped (leg 12: edits run once; invariant documented) |
| B-006 | No test sets a custom option on a pool | Coverage gap. | leg-06b §6 | done in leg-12 (test) |
| B-007 | Whole-list PATCH after an item delete in one batch is `set_twice` | The 6a batch rule; arguably surprising. | leg-06b §6 | parked (kept; see also B-072) |
| B-008 | Long TSIG algorithm form outside the OpenAPI enum | `hmac-md5.sig-alg.reg.int` is accepted by L3 (D9) but not in the enum; key `secret` is write-only yet read back as `"[REDACTED]"` (documented). | leg-06b §6 | done in leg-12 (documented as read-back only) |
| B-009 | Reservation `mac`/`hardware` round trip | A GET body PATCHed back is 400 `mac_and_hardware`; non-ethernet hosts give `mac: ""`; an imported `unknown-<n>` type cannot be PATCHed back (visible 400); the `hardware: null` test asserts only 200. | leg-06b §6 | done in leg-12 (documented only, Dan) |
| B-010 | `NewServer` mutates the caller's `*draft.Pipeline` | It sets `CommentPlaces`; the comment id is filled before the pipeline check and discarded on refusal. | leg-06b §6 | dropped (leg 12: intended, documented) |
| B-011 | `hasKind` / `onlyHashes` duplicated | Export them from `cst`. | leg-06b §6 | done in leg-12 |
| B-012 | Reorder `commentCheck` after `render.Compare` | Today a render defect that changes structure surfaces as 422 `anchor_moved`, which can mislead. | leg-07a §6 | done in leg-12 (structure first) |
| B-013 | `SecretChanges` with duplicate key declarations | An imported file may declare one key name several times; a reorder or delete can report the change on the wrong declaration (paths only, never values). | leg-07a §6 | parked |
| B-014 | Group ID carry limit on reconcile | A group whose body is edited while another group is inserted ahead of it, in one reconcile, gets a new ID. | leg-07a §6 | parked |
| B-015 | Shared-network POST `parent` is read-only | Create, then PATCH `parent`. | leg-07a §6 | parked |
| B-016 | Shared-network names matched case-insensitively | Stricter than dhcpd (which accepts `a` beside `A`, even identical names). An imported file with such a pair imports; the networks are reachable only as `ambiguous` (409) until fixed. Kept and documented in 7a. | leg-07a §6, §7.5 | parked |
| B-017 | `fixed_addresses` is IPv4-only | Carried from 6a; tied to DHCPv6 (B-039). | leg-06a §7 | parked |
| B-018 | Named and read-only API tokens | v1 has one bearer token (Dan, 2026-11-20); rotation by `token create` / `token delete`. | leg-06a §1.4; arch §15 | parked |
| B-019 | mTLS | Open since the architecture; bearer token chosen for v1. | arch §15 | parked |
| B-020 | One draft vs several named drafts | Open since the architecture; v1 has one draft. | arch §15 | parked |
| B-021 | Reconcile has no rebase / three-way merge | Reconcile needs an empty draft (409 `draft_not_empty`); a 3-way model merge would be its own design. | leg-08c §2, §6 | parked |
| B-022 | `Server.AuditFailures` exposed nowhere | Audit rows that could not be written are counted (6a R6) but not surfaced. | leg-08c §6; leg-06a R6 | parked |
| B-023 | Audit backlog may prune only partly per sweep | 5 s bound; the next daily sweep continues. Minor. | leg-08c §6 | parked |
| B-024 | Helper log line cut can leave part of a raw secret unmasked (M3) | A secret straddling the 512-byte cut; theoretical, dhcpd does not log secrets. | leg-08c §6 | parked |
| B-025 | `dhcpd_test_failed` e2e case | No construct found that the API accepts and `dhcpd -t` refuses; add the case if one turns up. | leg-08b §6; leg-08c §6 | parked |
| B-026 | Semantic drift depends on importer and `equiv` fidelity | A construct the importer normalised away but dhcpd honoured would be overwritten by the next deployment without a warning. Any importer or `equiv` gap is a drift gap. A standing risk to keep in mind on every conf-layer change. | leg-08c §6 | parked |
| B-027 | Audit 401 flood and audit retention | Carried from 6a notes. | leg-06a §7 | done in leg-08c |
| B-028 | `Pipeline.Deploy` / `SetBase`, `deployments`, `backups`, base move on deploy | Carried from 6a notes. | leg-06a §7 | done in leg-08b |
| B-029 | 6a carries to 6b (MAC fields beyond ethernet, comment anchors for the first item of a region, `SecretChanges` on key writes, secret-changed beyond global keys) | MAC/`hardware` done in 6b Task 5; first-of-region comments by R17 and 6b D6. Key-secret pairing by folded name done in 7a. Not re-verified for keys nested in groups. | leg-06a §7 | done in leg-06b / leg-07a |
| B-030 | 6b carries to leg 7 | Secret pairing by folded key name, `elsif`/`else` lookups, comment anchors in new regions, reworded `read_only_anchor`, last subnet removable with its shared network in one batch. | leg-06b §6 | done in leg-07a |
| B-031 | 8a notes for 8b (helper, `rw` config mount, drift reuse of `GET /v1/live`, "not yet installed" vs drift) | Helper and `rw` mount in 8b; drift redefined as semantic in 8c, so a hand-formatted file is no longer drift. | leg-08a §6 | done in leg-08b / leg-08c |
| B-032 | Reconcile after a restore (`deploy_unrecorded`, step `rollback`) | Resolved by `POST /v1/reconcile`. | leg-08b §6 | done in leg-08c |
| B-066 | Removing a define parameter the body still reads is accepted | API and importer accept it; dhcpd likely reads the name as an unset variable (empty at run time, silent). Dan to decide; needs a dhcpd probe. | leg-07b §6 | done in leg-07b (Dan: API refuses, importer warns; aeaba4f) |
| B-067 | `semVerdict` never asserts a Warning fires | It counts only Error findings, so a `sem:` accept fixture does not check that its Warning appears. | leg-07b §6 | done in leg-12 (`semWarn` two-way pin) |
| B-068 | Plan-time decode of model-independent expression errors | Optional Task 3 minor, not done. | leg-07b §6 | parked |
| B-069 | An on/define PATCH re-parses nested statements when events/params did not change | Cost only. | leg-07b §6 | parked |
| B-070 | Nested re-check on an on/define header change covers only nested if/switch statements | Conditions of nested blocks and the block's own statements are left to the final reimport check (still 422, generic message, no block named). | leg-07b §7.8 | parked |
| B-071 | Expression node cap skips the text form | `exprjson.Decode` caps JSON trees only; `{"text": …}` is bounded by the body limit. Cost only. | leg-07b §7.8 | parked |
| B-072 | Pool create + option PUT on it in one batch is `set_twice` | The 6a batch rule (like B-007): create the pool, then set its options in a second request. Found in leg 12 Task 1. | leg-12 §6 | done in leg-13b (create then edit one new entity in one batch accepted) |
| B-073 | Warnings repeat on every write | Mooring returns every Warning on every write (dhcpres showed only new ones). With `MOORING_PROFILE=ns10`, ns10's 25 pre-existing warnings (10 pair bases without MAC, 12 VLAN 30/40 hosts not on AdGuard only, 1 base sets DNS, 1 ads without Technitium, 1 lone ads host) appear in every response. Options: fix the data, accept, or make warnings baseline-relative core-wide. Dan to decide. 2026-12-05: 7 warnings on ns10. | leg-09a §6 | open |
| B-074 | Leg 9a profile API polish | NewServer→writeTable wiring has no direct test; profile `Pattern` prefix unchecked; ns10 Views discard the (already validated) `canonKey` error; ns10 duplicates the strict `invalid_body` decoder (cannot import api); `GET /v1/profile/subnets` builds then deletes `subnet`; profile read non-200 maps only 400/404. | leg-09a §6 | parked |
| B-075 | Record-only polish | `deploymentDDNS` doc comment wrap; `TestRestoreRecordOnly` lacks a backup-file assertion; no record-only-restore-with-drift test; `begin` re-reads the base revision. | leg-09a §6 | parked |
| B-093 | PATCH with an unchanged name summarises as "rename a to a" | Cosmetic summary wording on reservations and other named families. | leg-13b §6 (Task 2) | open |
| B-096 | Lone POST of a shared network or failover peer asserted only via batch | A lone create is L3-refused (needs a subnet / peer partner), so 201 + Location are only covered inside batches. | leg-13b §6 (Task 4) | open |
| B-098 | Effect and anchor label polish | `Effect.kind` has no OpenAPI enum; the omapi-key reference effect subject uses the parent label (id), not a name path; `anchor_label` keeps the `block:<id>` form for blocks. | leg-13b §6 (Tasks 5b, 6) | open |
| B-099 | `added` effects of creates without an id get a fresh id per run | Dry run and apply then differ in those ids (the web always sends ids). | leg-13b §6 (Task 6) | open |
| B-100 | Reference effects for holders with no entity id | After #27, a holder in the global scope or a branch is still matched by kind and name, so a new reference there can be labelled as following a rename. Labels only. | leg-13b §6 (#27) | open |
| B-129 | `wrong_kind` / `read_only` codes are mixed | `wrong_kind` is 400 for an id of another kind but 422 for the `ddns_hostname` refusals; a non-single-text `ddns-hostname` is called "set by expression"; a number/array `ddns_hostname` gives a generic decode 400, untested. | leg-15a reviews | open |
| B-130 | Case-only rename leaves `ddns-hostname` in the old case | Rename follows only an exactly equal value, so `Host1` → `host1` keeps `Host1` as the DNS name. | leg-15a final review | open |
| B-131 | `ddns_hostname` test gaps | The POST `/statements` duplicate test passes on any refusal; POST with explicit text plus an expression statement is untested. | leg-15a Task 2 review | open |

## Conf and semantics

| ID | Title | Context | Source | Status |
| --- | --- | --- | --- | --- |
| B-033 | Branch `fix/param-expressions`: server-parameter `= expression` form | dhcpd accepts it, import refuses it (confirmed with `dhcpd -t`). Task 1 done; Task 2 stopped at RED. Resume from `docs/design/fix-param-expressions.md` §4 on that branch, if the file exists there (it is not on this branch). | leg-06a §7; leg-08c §6; session 2026-11-30 | done in leg-15a (2026-12-10) |
| B-034 | `ddns-txt` DNS test and the import decision | ns10's 34 `ddns-txt = "…";` lines do nothing. Dan: test in local containers (dhcpd plus throwaway DNS, a reserved host with and without the line) before choosing (a) remove by hand, (b) import accepts and drops them, (c) carry through. Scheduled first for leg 6, then moved to leg 8. **No leg note records that the test ran.** Today they stay `Verbatim`, listed as a warning on import; a hand edit of one is drift (8c). Open question for Dan. | leg-02 §7.1; leg-05a §3.2; leg-06a §1.5, §7; leg-08c §5 | parked (open question) |
| B-035 | `};` after a block | Check with the dhcpd -t container whether dhcpd accepts `};` after a block; Mooring rejects it as an empty statement. | leg-01 §9 | parked |
| B-036 | Neutral package for `Pos`/`Error` | Parser errors reuse `*lexer.Error`; consider `internal/conf/pos`. Not confirmed done in later legs. | leg-01 §9 | done in leg-02 (`internal/conf/pos`) |
| B-037 | Catalogue housekeeping | `BlockScope` keeps its own header-to-scope map apart from the catalogue (two places to edit for a new block type); `SetTestTable` swaps the global registry, so catalogue tests must not use `t.Parallel()`. | leg-02 §8 | parked |
| B-038 | Corpus coverage gaps | One Sample per entry, so scope-specific argument forms are unit-tested only; 32-bit overflow for `L`/`l` formats not corpus-exercised (and expression numbers above 2^31 are accepted, then wrap in dhcpd's atoi: leg-07b §7.8); a reject fixture proves refusal, not that the intended check fired. | leg-02 §8; leg-03 §5; leg-04 §4 | parked |
| B-039 | DHCPv6 | Out of scope; DHCPv6 option spaces are Unsupported. "Later" in the architecture. | arch §15; leg-03 §1 | parked |
| B-040 | `execute` as an explicit feature | Unsupported everywhere (Dan, leg 4); could return as a separate, explicit feature if ever needed. | leg-04 §2.1 | parked |
| B-041 | Leg 2 to 4 carries into leg 5 (group-only-hosts no-effect, `authoritative` in a group, global-only `lease-id-format`/`db-time-format`, contradictory pairs, conditional reporting, harmful-but-sent options, expression re-parse and printer, Allman comment anchoring) | All handled in 5a/5b (warnings for harmful options, errors or warnings for the rest). | leg-01 §9; leg-02 §8; leg-03 §5; leg-04 §4 | done in leg-05a / leg-05b |
| B-042 | Anonymous Group/Pool keys; ordinal paths are not identifiers | Group IDs (`g-…`, Dan) in 7a; pool key = first range as written (6b D3). Also the 5a masked-secret input policy (decided in 6a). | leg-05a §5 | done in leg-06a / 06b / 07a |
| B-043 | `vendor-option-space` / `site-option-space` declared-space check | Dan's ruling 2026-11-29: left as is. | leg-06b §6 | dropped |
| B-044 | L3 reference check for `omapi-key` | Dan 2026-11-29: kept as is. Delete of a named key is refused (D7); an `omapi-key` naming an undeclared key can still be written or imported, and `dhcpd -t` refuses such a file. | leg-06b §6 | dropped |
| B-045 | Zone with no servers on import | Dan 2026-11-29: kept as is (D8); the API refuses it at write (422 `zone_no_server`), import accepts it. | leg-06b §6 | dropped |
| B-126 | `Effective(pool)` for a shared-network pool sees sibling subnets | For a pool directly in a shared-network body, `semantic.Effective` also takes statements of the sibling subnets. Check against dhcpd's scope chain (the leased address's subnet group may legitimately apply) and fix or document. The ns10 dyn check works around it. | leg-15a Task 3 | open |
| B-127 | `S-computed-param` noise | A computed gate that a literal gate already decides still warns. | leg-15a Task 1b re-review | open |

## Deploy and ops

| ID | Title | Context | Source | Status |
| --- | --- | --- | --- | --- |
| B-046 | Merges pending, in order | Merge 8c, then 7a, then 7b (stacked branches: 7b on 7a on 8c). Each needs Dan's explicit go ("merge PR #N?"). Merged 2026-12-01 (main c1eb1ae). | session 2026-12-01; leg-07a, leg-07b headers | done (2026-12-01) |
| B-047 | ns10 upgrade from 8b to 8c | Done 2026-12-01 with Dan's go at each step, straight to main c1eb1ae (8c + 7a + 7b), per `deploy/README.md` §10: migration 0005, backup `data.bak-954b703`, validate ok, drift false, `rendered_equal` true; 8b images removed. API token rotated the same day. | session 2026-12-01; leg-08c §5 | done (2026-12-01) |
| B-048 | `MOORING_TARGET_STOP_S` on ns10 is 2; cleaner fix is `init: true` | dhcpd ignores SIGTERM, so each restart costs Docker's stop timeout (about 10 s) unless the variable is set; Dan set 2 on 2026-11-29. Cleaner: `init: true` on the isc-dhcpd container so dhcpd handles SIGTERM. Needs Dan's go on ns10. | leg-08b §6; session 2026-11-29 | parked |
| B-049 | Postgres as a second store dialect | Kept possible by the `internal/store` interface (second dialect, second migration directory). | leg-06a §1.1 | parked |
| B-050 | Clustering / replication | Future direction only, an application-layer protocol over ent mutation hooks; not a planned leg. | arch §6.4; leg-06a §1.1 | parked |
| B-051 | DDNS feedback is pull only | `GET /v1/ddns` and `ddns_failures` on the latest applied deployment; no push alerting. A client or a later leg can poll. | leg-08c §2, §6 | parked |
| B-065 | Confirm: first hand install no longer required before the first deployment | 8c made drift semantic, so a hand-written live file is not drift; README §8 dropped the "first install by hand" requirement (the empty-draft layout install stays recommended). Logged in leg-08c §7.7 for Dan to confirm. On ns10 moot (its file already renders byte-identical). | leg-08c §7.7 | done (confirmed by Dan 2026-12-01) |
| B-052 | Reconciled hand layout stays on ns10 until the next deployment | After a reconcile `rendered_equal` stays false until the next deployment rewrites the file in Mooring's layout, content kept. Informational. | leg-08c §6 | parked |
| B-132 | dhcpd log parsing edges | Hardware other than 6 bytes gives no event; octets >255 and upper-case `IN-ADDR.ARPA` unvalidated; the MDL `file.c(N): ` prefix shape is unconfirmed against the binary; check whether dhcpd escapes a client hostname with an embedded newline (a forged log line). | leg-15b1 reviews | open |
| B-133 | Spool edges | A failed `syncDir` at rollover leaves an empty segment and Appends fail until restart (loud, self-heals on restart); a torn tail is truncated without a log line; doc that `After` skips dropped segments and `Notify` must precede `After`. | leg-15b1 reviews | open |
| B-134 | Follower edges | A Docker die arriving after the 5 s wait reports the death twice (inspect-built and streamed, different ids); the real-Docker test skips on a daemon stall (logged). | leg-15b1 reviews | open |
| B-135 | Helper health beyond sockets | Healthcheck proves only that both sockets accept: a wedged follower stays healthy, and `restart: unless-stopped` does not restart an unhealthy container. Have the follower stamp its last progress and report staleness (15b-2's API watchdog). | leg-15b1 reviews | open |
| B-136 | Event publisher test gaps | No e2e for "publisher dies, helper turns unhealthy" (run the image read-only without a state volume); no test that the events server stays silent on connect-and-close; no test for the first-run baseline race fix; `events` summary line's idle wording (trivial). | leg-15b1 reviews | open |
| B-137 | Corrupt cursor or spool crash-loops the publisher | `publish-events` exits on every start, restarted every 60 s (logged, unhealthy), never self-heals. Manual recovery is in README §11; consider an automatic reset with a `spool-reset`/`no-cursor` gap. | leg-15b1 reviews | open |
| B-138 | dhcpd NAK and uid-duplicate lines as events | `DHCPNAK` and `uid lease … is duplicate` (frequent on ns10) are not events (ruling 15b-9). Add if wanted. | leg-15b1 reviews | open |
| B-139 | Helper spool reset past the API cursor skips events silently | If the helper's `helper-state` volume is recreated and the new spool grows beyond the API's stored cursor before the API reconnects, `after=N` skips the new 1..N with no gap. Fix: a spool epoch/id in the events protocol and cursor. Dan's silent-failure rule. | leg-15b2 reviews | open |
| B-140 | Flaky dhcpevent timing tests | `TestServerTightAppendLoop` (895/1000 under load) failed once in a gate run; earlier `TestContainerRecreatedGap` (fixed in 15b-2). Make them load-independent. | leg-15b2 reviews | open |
| B-141 | Recreated container: two overlapping gaps | With no Docker start replayed, the follower adds a `docker-events` gap beside `container-recreated` for the same period (over-report). | leg-15b2 reviews | open |
| B-142 | Event store edges | `ReceivedAt` from the caller ignored; BeforeID ignored without BeforeTime; uint64 seq vs SQLite int64; no guard on zero event time; retention can drop the only `dhcpd-started` of a dhcpd running > 90 days (then `loaded_at` empty). | leg-15b2 reviews | open |
| B-143 | Gate and subscriber edges | Replay basis taken at the first line, not the dial; `LastDeployment` loads the whole deployments table per check; no overall bound on a check; SSE `dhcpd` not sent when only `loaded_at` changes; live `dhcp-event` volume can evict slow SSE clients; gate OnDeployEnd hook runs before the drift check's (self-corrects). | leg-15b2 reviews | open |
| B-144 | 15b-2 test gaps | Empty last page of `/v1/dhcp-events`; 404 code; `invalid_cursor` variants; failed prune does not fail a lease sync; tests restore package vars (t.Cleanup); `serve` defer order has no seam; `retry_in` dropped from the reconnect log. | leg-15b2 reviews | open |
| B-145 | 15b-2 residuals | While the store keeps failing, each subscriber retry opens the gate briefly (at 1, 2, 4 … 60 s); dhcpd running but not Ready shows reason `not-running`; a ctime read error with `loaded_at` set and the gate open shows `loaded`, not `unknown` (ruled acceptable). | leg-15b2 final re-review | open |

## ns10

| ID | Title | Context | Source | Status |
| --- | --- | --- | --- | --- |
| B-053 | Test host `mooring-test-imaginary` on ns10 | MAC 02:00:00:6d:6f:01, 192.168.40.140, deployed on ns10 as a test (first deployment). Remove it with Dan's go. | session 2026-11-29/30 | open |
| B-076 | Deploy leg 9a to ns10 and set the ranges | README §10 upgrade (migration 0006; binary rollback after the first v2 revision needs the data backup); optionally `MOORING_PROFILE=ns10`; then a draft setting VLAN 30/40 ranges (static .2–.19, reservation .20–.150) and its record-only deployment. Each step Dan's go. | leg-09a §6 | done (2026-12-03: ns10 on c066f02, MOORING_PROFILE=ns10, ranges deployed record-only) |
| B-054 | `dhcpd.conf` permissions on ns10 | `dhcpd.conf` and its backups chmodded 640 on 2026-11-29. The leases files stay 644. For history. | session 2026-11-29 | done (2026-11-29) |
| B-055 | isc-dhcp config location | Stays at `/dockerdata/data/isc-dhcp/config` until Dan moves it under `/dockerdata/<project>/`. | leg-08a §2 | parked |
| B-056 | Leg 9: ns10 site profile | Profile mechanism and the `ns10` profile (§5.7); acceptance: dhcpres C2/pair/twin behaviour reproduced on the ns10 fixture. Split by Dan 2026-12-03: 9a (mechanism, ranges, checks) built; 9b re-scoped by Dan 2026-12-05: reservation pairs dropped (per-device filtering moves to a separate AdGuard Home mechanism of Dan's); 9b = leases mirror + history + free-address grid ([design](design/2026-12-05-leases-and-grid-design.md)). | arch §13; leg-09a | 9a done in leg-09a; 9b done in leg-9b (merged and deployed 2026-12-05) |
| B-057 | Leg 11: cut-over | Largely done in practice: Mooring runs on ns10, import and the first deployment happened 2026-11-29/30, and dhcpres is no longer used for writes. **No leg note says so**; the architecture's leg 11 and §11 step 4 (dhcpres stops being used for writes, `template/` kept as an archive) are not marked done. Open question: record leg 11 as done (or re-scope it to the remaining ns10 steps B-046 to B-048, B-053) at the next review. | arch §11, §13; session 2026-11-29/30 | done (recorded in leg 12, Dan; arch §11) |
| B-101 | Prune ns10 backups and old images | `data.bak-*` and `.env.*` back to c1eb1ae (each data backup holds the TSIG secret) and the old mooring images. With Dan's go. | leg-13b §6 | done 2026-12-05 (kept data.bak-d7fe883, .env.d7fe883, d7fe883 images) |
| B-103 | Retire the pair-era ns10 checks | `ns10-pair`, `ns10-twin-alone`, `ns10-dns` describe the dropped pair/twin approach and make most of ns10's warnings (B-073). Dan 2026-12-05: retire them, as a separate item outside leg 9b. | session 2026-12-05 | open |
| B-128 | ns10 DNS-lifecycle checks: edges | Shared-network pool check ignores a global/group `ddns-hostname` (possible false Warning); host check ignores `ddns-updates off` and gives nothing for a computed `ddns-updates`; `walk0` copies semantic's id/path rules (group-nested path untested). | leg-15a reviews | open |

## Client and UI

| ID | Title | Context | Source | Status |
| --- | --- | --- | --- | --- |
| B-058 | Front end (web UI) | Dan wants an actual front end. A browser cannot send the bearer token, so today the API works only through curl/Postman. Idea: web UI and the `moor` CLI on the same API, a login holding the token. Designed 2026-12-03 (`design/2026-12-03-frontend-design.md`). | session 2026-11-30 | promoted to leg-10a–10d |
| B-059 | Leg 10: `moor` client | To be discussed with Dan (scope, relation to a web UI B-058, commands mirror dhcpres per arch §10). Moved after the web front end (Dan, 2026-12-03). | arch §10, §13; session 2026-11-30 | parked |
| B-077 | Expired sessions are never pruned | A session that expires and is never presented again stays as a row (tiny; token delete cascades). Prune with the audit retention job. | leg-10a review M3 | open |
| B-078 | Dry-run polish | (a) `Deploying()` is checked after `Preview` released the lock (harmless: random test file name); (b) concurrent dry runs are unbounded `dhcpd -t` runs (authenticated only; a small semaphore later); (c) migration 0007's `audit_log` rebuild resets the AUTOINCREMENT sequence (ids unreferenced). | leg-10a review M2a/M2c/M4 | parked |
| B-079 | Deploy leg 10a to ns10 | Needs migration 0007 and the data backup first (README §10/§11). Each step Dan's go. Dan, 2026-12-03: deploy once the front end is ready to be used; then: after leg 10c (not 10b). Covers 10a+10b+10c together. | leg-10a §6; leg-10b §7 | done (2026-12-03, 10a–10c on ns10 at 7436c77) |
| B-080 | SvelteKit route announcer trips the CSP | `div#svelte-announcer` has a static `style` attribute in Kit's root component; one CSP console message per load (hidden by theme.css). Option: `style-src 'self' 'unsafe-hashes' 'sha256-…'` for that fixed value. | leg-10b §6 | open |
| B-081 | Deploy result wording | Headings fall back to raw problem codes (`live_mismatch`); the 409 drift refusal's `semantic_diff` is not shown. | leg-10b review M3 | open |
| B-082 | Static asset serving polish | Missing asset paths get index.html (200) instead of 404; `_app/immutable/*` without long-lived cache headers. | leg-10b review M6 | open |
| B-083 | General "answer ⊆ schema" OpenAPI test | Four spec/answer gaps found in 10b; per-endpoint tests exist; a generic check over every route would catch the rest. | leg-10b §6 | open |
| B-084 | Gate schema check compares to the index | `git diff` (worktree vs index): a regenerated, unstaged `schema.d.ts` fails; compare to HEAD instead. | leg-10b ledger | open |
| B-085 | Subnet answer carries its key; e2e on a reused stack | The UI rebuilds the subnet key (`paths.ts`, mirrors `model.SubnetKey`); the Pool answer has `key`, Subnet does not. `reservations.spec` fails on a reused stack (its edit is already applied). | leg-10c review M6 | open |
| B-086 | Key + zone in one batch | Bodies holding a key secret are never queued (localStorage, D7), so a new key and a zone using it need two steps. Option: hold secret-bearing ops in memory only. | leg-10c §6 | open |
| B-087 | Attribute L3 findings to batch steps | Whole-config findings (e.g. S-dup-mac) have no operation index; the batch page shows them above the steps. | leg-10c §6 | open |
| B-088 | `render.SetRenderHook` is exported | A test seam (corrupts rendered bytes before the self-check's re-import) moved out of `export_test.go` so `internal/draft` tests can use it; production never calls it. Consider an internal test package or build tag. | leg-13a §6 | open |
| B-089 | `model.NewBlockID` panics on an unknown kind | Unreachable today (`parseBlock` validates the kind first); return an error if a caller ever passes user input unchecked. | leg-13a §7.6 | open |
| B-090 | Entity ids in the API (leg 13b) | `POST /v1/ids`, id paths, create with id (409 `id_taken` across kinds), references by id + rename cascade, profile re-key, `W-id-*`/`Identities` on answers, `reserved_comment`. | entity-ids design §5.5, §7; leg-13a §6 | done in leg-13b (ns10 af813f6, 2026-12-05; 13c marker deployment done) |
| B-091 | Bugs and UI fixes from first use of the web UI | #13 client id escapes, #15 ns10 profile 500 on unplaced host, #17 edit a batch step through its form, #19 reservations per subnet, #21 column spacing, #23 edit a statement in place; each issue + `fix/<n>-…` branch, merged and deployed. | sessions 2026-12-03/04 | done (2026-12-04, ns10 at 20fc479) |
| B-092 | Read-only leases view per subnet | Active leases (dhcpd.leases) per subnet, reservations excluded, clashes flagged. Dan 2026-12-03: plan into 9b with pairs and the free grid; after the entity-ids legs. | session 2026-12-03 | promoted to leg-9b |
| B-094 | openapi-fetch percent-encodes `=` in typed path params | The server decodes it; hand-built links stay unencoded. Cosmetic. | leg-13b §6 (Task 2) | open |
| B-097 | A queued key create carries no secret | Secrets are never queued, so a batch key create cannot apply; pre-existing. | leg-13b §6 (Task 5a) | open |
| B-104 | Truncated snapshot leaves subnet ids | A truncated snapshot changes no lease, so `subnet_id` is not refreshed until the next complete one; and no recompute after a live adopt or import. Both self-heal on the next snapshot. | leg-9b §6 | open |
| B-105 | Lease sync bookkeeping | Stored `lease_sync.counts.pruned` is 0 (the answer carries the real value); `ia_*` underscore spellings in the parser unconfirmed against the dhcpd lexer. | leg-9b §6 | open |
| B-106 | Shared socket listen helper | `listen()` (umask, 0660, group) is duplicated in `cmd/mooring-helper` and `cmd/mooring-leases`. | leg-9b §6 | open |
| B-107 | Grid polish | A leased-cell click highlights the row without scrolling; dark reserved tint is the `--ok-bg` token; grids only for /22 and smaller (a summary view for larger subnets). | leg-9b §6 | open |
| B-108 | Reserve device: re-seed keeps only name and MAC | On `/reservations/new?lease=…`, changing the picked address re-keys the form; fields other than name and MAC typed before the pick are lost. Pass the address into the form instead of re-keying. | leg-9b §6 | open |
| B-109 | Subnet ranges panel (leg 14b) | All ranges of a subnet in one panel, each row staged through a backend check; takes "site profile (ranges)" out of 10d. Built after 14a. ([design](design/2026-12-05-drift-watch-and-ranges-design.md) §9) | session 2026-12-05 | done in leg-14b |
| B-110 | Drift watch and drift-aware writes (leg 14a) | Automatic drift check on `dhcpd.conf` changes, SSE to the GUI, trial merge, reconcile rebase. ([plan](plans/leg-14a-drift-watch.md)) | session 2026-12-05 | done in leg-14a |
| B-111 | Leases watcher polling | `mooring-leases` polls (safety net 5 min, helper status); Dan's rule: no polling unless no way around it. Review separately; 14a keeps its behaviour. | leg-14a §6 | open |
| B-112 | Drift overlap with the draft itself: no way-out hint | When a hand edit overlaps a stored draft change, every write is refused with `drift_overlap` (`draft[i]`) but the answer does not say the exits (discard the draft, or edit the file back). Add the hint to the message and the web band. | leg-14a final review M5 | done in leg-14b |
| B-113 | Event stream outlives its session | `GET /v1/events` keeps streaming after the session expires or the token is revoked; close streams on logout/expiry. | leg-14a final review M6 | open |
| B-114 | `drift_events` pruning and atomic record+resolve | The table is never pruned (tie to audit retention); `DriftRecord` and the resolve of the previous row are two statements, not one transaction. | leg-14a final review M7 | open |
| B-115 | Batch body decoded twice; legacy name paths in opEntity | `handleBatch` decodes the request twice; `opEntity` treats a legacy name path (`/v1/subnets/<name>`) as global scope — check no write route still accepts a name. | leg-14a 6b minors | open |
| B-116 | filewatch: `Rearmed` does not refresh `last` | After a re-arm the next poll tick may call `Changed` once more (harmless: the check is idempotent). | leg-14a T1 minor | open |
| B-117 | Drift watch: a failed start-up check is not retried | The first check runs in `OnStart` after `last` is captured; if it fails (e.g. SQLite busy at boot) the poll sees no change, so a hand edit made while Mooring was down stays unshown until the file changes or a deploy ends. Retry the start-up check on the next poll tick (same mechanism as I1). Deploy still refuses on its own drift check. | leg-14a re-review N1 | done in leg-14b |
| B-118 | Stage skips the batch's base-id check | `POST /v1/draft/batch/check` does not run `checkBaseIDs` (R7-c, the batch's Prepare hook): a POST whose id is already taken in the base passes Stage and is refused only at batch test. | leg-14b T2 minor, final review M6 | open |
| B-119 | Stage: stale ETag with an invalid batch answers 422, not 412 | `handleStage` plans the batch before comparing If-Match with the head, so a stale tab with a bad step sees the step's refusal instead of "reload". Compare the ETag first. | leg-14b final review M3 | open |
| B-120 | Stage applies steps 0..step only | For a replaced step in the middle of the batch, later steps' edits are not run at Stage (planning still is); an edit refusal of a later step shows only at batch test (ruling 14b-4 says any step's refusal refuses Stage). | leg-14b final review M4 | open |
| B-121 | Ranges panel does not refresh on drift or draft change | The panel reads its data once; after a drift event or another tab's write it shows old values until reload (Stage then answers 412 via the load-time ETag). Reload it on `drift` events and draft changes. | leg-14b final review M7 | open |
| B-122 | Ranges panel: overlapping loads and a thrown Stage | Two overlapping `load()` calls have no stale guard (the later answer may lose to the earlier); a network error thrown inside a row's Stage is an unhandled rejection (no message on the row). | leg-14b fix-wave re-review | open |
| B-123 | dhcpd load check: false `stale` and a missed edit | An identical rewrite or a chmod of the live file reads `stale` (ctime moves, content does not); a hand edit within 10 s of a dhcpd start is not flagged (grace for the entrypoint's `chown -R /config`). A content hash taken at dhcpd start would close both. | #37; leg-14b §6 | open |
| B-124 | Restart dhcpd from the web | #37 reports `stale`/`not_running` but the restart stays a hand step; a hand `docker restart` sends no `dhcpd` event. Dan (2026-12-06): yes, plan it — a restart button (helper restart op, audited, behind a confirm) for a later leg. | #37; leg-14b §7.6 | open (planned) |
| B-125 | ns10-C3 refusal does not say where | The `ns10-C3` finding (range overlap) does not name the subnet or the overlapping addresses, so the user has to find them by hand. Name the subnet and the first and last overlapping address in the message (and in the Stage/batch-test answer). | Dan, leg-14b §6 (2026-12-06) | open |

## Process

| ID | Title | Context | Source | Status |
| --- | --- | --- | --- | --- |
| B-060 | Leg 7b Task 6 slimmed: no Postman update for 7b | Dan's decision 2026-12-01. | session 2026-12-01 | dropped (for 7b) |
| B-061 | Top-level `README.md` is stale | Says "planned" and calls the helper a systemd socket. Refresh approved by Dan, folded into 7b Task 6. | session 2026-12-01 | done in leg-07b |
| B-062 | Leg 7b notes §5 and §6 unwritten | "Filled in by the last task"; 7b's results, notes for later legs and the B-002 check depend on them. Progress and pending rulings are in leg-07b §4 (checkpoint 2026-12-01). | leg-07b §4–§6 | done in leg-07b |
| B-063 | Licence and public/private repo | The repo is private; target-agnostic suggests an open-source licence and a public repo at some point. Dan's decision, before others can use it. | arch §15 | parked |
| B-064 | The name | "Mooring" is a working name (alternatives Lessor, Leash, Dibs, Quartermaster). | arch §15 | parked |
| B-095 | Legacy API tests run through a name→id path translation | `fixture.do` translates name paths for ~230 older tests; it could hide a regression. Move them to explicit ids over time. | leg-13b §6 (Task 4) | open |
| B-102 | Subagent habits to correct in briefs | Implementers write a Sonnet co-author trailer (the controller amends to the session attribution); test-first order slipped in 13b Tasks 2, 3 and #25. Consider stating both in the `mooring-brief` template. | leg-13b §6 | open |
