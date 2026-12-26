# Mooring backlog

**All planned work and todo** (Dan, 2026-12-12). The
[timeline](#timeline) at the top orders it: groups of items in the order
they are planned, each with an approximate date. Below the timeline the
entries are listed by area (API, conf, deploy, ns10, client and UI,
process), numbered `B-NNN` in the order they were raised, so the numbers
read chronologically. One entry per idea.

What is being worked on now, and what starts next, is in
[`legs-index.md`](legs-index.md); what is merged and deployed
is in [`legs-done.md`](legs-done.md). The leg notes in
`docs/design/` stay the source of truth for what was decided; decisions are
indexed in [`design/decisions-index.md`](design/decisions-index.md).
Closed entries stay listed, with their status, for history.

**Each entry is its own file** in [`01.legs-backlog/`](01.legs-backlog/),
named `B-NNN-<slug>.md` (status, area, timeline group, source, context).
This page is the index: read it to find work, then open only the files
of the items at hand. A new entry is a new file with the next free
number, a row in its area table here, and a place in a timeline group.

Status values: **open** (action pending), **parked**, **promoted to leg-NN**,
**done in leg-NN** (or "done", with a date), **dropped**. Last swept
2026-12-25 (legs 29 to 34), 2026-12-22 (legs 21, 22, 23, 24), 2026-12-18 (legs 19, 20; 17d, 17e, 18b; N11 and N4 done), 2026-12-17 (legs 17c2, 18a), 2026-12-12 (legs 16a, 16b, 17b), 2026-12-11 (leg 15e; leg 15d; again after the live DNS session and fixes #52/#53), 2026-12-10 (also legs 15a, 15b-1, 15b-2, 15b-3 and 15c; legs 14a and 14b; also legs 9b, 10a, 10b, 10c, 13a, 13b and issues #13–#32), against leg notes 01 to 08c, 09a and 12, leg 7b's results and the
architecture doc (§11, §13, §15). 7b's, 12's and 9a's carries are swept.

Last swept 2026-12-25: ns10 5641437 = main (documents only since).

## Timeline

Approximate: Claude's estimate, re-estimated at each checkpoint; Dan
chooses what starts. Each ID's file is `01.legs-backlog/B-NNN-*.md`. Dates Dan has pinned are in **bold**. The first one
or two groups are also listed as **Next** in the legs index.

| # | When (approx.) | Group | Items | Why / size |
| --- | --- | --- | --- | --- |
| N1 | done 2026-12-18 (legs 20a/20b) | **Event pipeline reliability** ✅ | B-139, B-137, B-135, B-140/B-154, B-141, B-170, B-179 | B-139 can skip events with no gap reported (silent-failure rule): a spool epoch in the events protocol and cursor. Self-healing spool/cursor, helper health beyond sockets, the load-dependent flaky tests. Medium. |
| N5 | done 2026-12-22 (leg 21) | **Event and history edges** ✅ | B-142, B-143, B-144, B-145, B-146, B-147, B-148, B-149, B-150, B-151, B-132, B-133, B-134, B-136, B-138, B-182, B-186 | Leftovers from the 15b–15c reviews. Start with B-146 (MAC filter is case-sensitive), B-150 (history gaps only logged) and B-149 (restore drops comments). Medium, can be split. |
| N8a | done 2026-12-18 (leg 19) | **Session event stream (security)** ✅ | B-113 | The GUI event stream outlives its session. Small; split from N8 so it is not left until January. |
| N6 | done 2026-12-22 (leg 23) | **API refactor (structure only)** ✅ | B-095, B-106, B-115, B-118, B-119, B-120 | Tests off the name→id translation; `blocks.go` split; one socket helper; the Stage and batch order bugs fixed. Medium. |
| N7 | done 2026-12-22 (leg 24) | **Conf and semantics edges** ✅ | B-100, B-126, B-127, B-128, B-129, B-130, B-131, B-123 | Scope chain for shared-network pools, case-only rename, `wrong_kind` codes, a content hash for the dhcpd load check. Small items, together. |
| N12 | done 2026-12-22 (leg 22, with N8) | **UI redesign leftovers** ✅ | B-168, B-169, B-171, B-172, B-174 | Blocks editor, the 17b pages onto `EntityPage`, and the 17b/17b2/17c1/17c2 review minors. Medium; can be split by page area. |
| N8 | done 2026-12-22 (leg 22) | **UI polish** ✅ | B-107, B-108, B-122, B-080, B-081, B-082, B-083, B-084, B-085, B-086, B-087, B-094, B-097, B-180 | Grid, reserve-from-lease form, CSP, static assets, schema tests. Small items. |
| N9 | done 2026-12-23 (leg 25) | **Small API, model and ops minors** ✅ | B-077, B-088, B-089, B-093, B-096, B-098, B-099, B-104, B-105, B-114, B-152, B-163, B-164, B-165, B-173, B-177, B-178, B-183, B-184, B-185, B-188, B-190, B-192, B-193, B-194 | Open items that had no group until 2026-12-12 (B-163–B-165: leg 16b review minors): session pruning, panics on unknown kinds, summary and effect wording, lease-sync bookkeeping, `drift_events` pruning, 15d minors. Small; in slices by area. |
| N14 | done 2026-12-23 (PR #222) | **Nested block in an empty switch branch** ✅ | B-195 | Bug #214: answered 500 and stored nothing. |
| N13 | done 2026-12-24 (leg 26) | **Helper progress signal** ✅ | B-181 | Notice a hung log or event stream, or a stuck follower, while Docker still answers; without polling. Moved out of N9 on 2026-12-23. |
| N15 | done 2026-12-24 (leg 27) | **Deployments pages, preserved copies, retention** ✅ | B-198 | Dan, 2026-12-24. Three slices. |
| N16 | done 2026-12-24 (leg 28) | **Deployment details: path, file, differences** ✅ | B-201 | Dan, 2026-12-24. One slice. |
| N17 | done 2026-12-25 (legs 29 to 32) | **Durable operations: DNS records, deployments and change sets on DBOS** ✅ | B-203 | Dan, 2026-12-24. Slices A and B (leg 29), C (leg 30), E (leg 31) and D (leg 32). |
| N18 | done 2026-12-25 (leg 33) | **DBOS status view** ✅ | B-208 | Dan, 2026-12-25, after leg 32. Read-only. |
| N19 | done 2026-12-25 (leg 34) | **Pages on every long list** ✅ | B-212 | Dan, 2026-12-25. Small to medium. |
| N10 | distant: February 2027 or later; **not now** (Dan 2026-12-12) | **Leg 11: cut-over note** | B-057 | Write the leg-11 (cut-over from dhcpres) leg note: what the cut-over did on 2026-11-29/30, that dhcpres is no longer used for writes, `template/` kept as an archive. Leg 12 recorded leg 11 done in the architecture (§11, §13, c9462ba); this leg gives it its own note, linked from `legs-done.md`. Small. |
| — | no date | **Parked by Dan** (do not start without asking) | B-059 `moor` laptop client, B-039 DHCPv6, B-049 Postgres, B-050 clustering, B-018 named tokens, B-019 mTLS, B-020 several drafts, B-021 three-way merge, B-063 licence and public repo, B-064 the name | Ideas Dan keeps for later. |
| — | no date | **Parked minors** (revisit when touching that area) | B-001, B-004, B-007, B-013, B-014, B-015, B-016, B-017, B-022, B-023, B-024, B-025, B-026, B-034, B-035, B-037, B-038, B-040, B-048, B-052, B-055, B-068, B-069, B-070, B-071, B-074, B-075, B-078, B-191, B-196, B-197, B-199, B-202, B-204, B-205, B-206, B-207, B-209, B-210, B-213, B-211 | Known and harmless today; each entry says why it was parked. |

Housekeeping items (B-053) are in the legs index.

## API

| ID | Title | Status |
| --- | --- | --- |
| [B-001](01.legs-backlog/B-001-class-match-expressions-as-json-trees.md) | Class match expressions as JSON trees | parked |
| [B-002](01.legs-backlog/B-002-parse-every-statement-after-custom-option.md) | Parse every statement after custom option definitions | done in leg-12 (verified; no fix, leg-12 §7.2) |
| [B-003](01.legs-backlog/B-003-malformed-subnet-keys-give-404.md) | Malformed subnet keys give 404 | done in leg-12 (400 `invalid_key`) |
| [B-004](01.legs-backlog/B-004-custom-definition-that-redefines-a-built.md) | Custom definition that redefines a built-in option name | parked (Dan, leg 12: already loud) |
| [B-005](01.legs-backlog/B-005-lateoptions-resolve-writes-into-a-shared.md) | `lateOptions.resolve` writes into a shared placeholder pointer | dropped (leg 12: edits run once; invariant documented) |
| [B-006](01.legs-backlog/B-006-no-test-sets-a-custom-option.md) | No test sets a custom option on a pool | done in leg-12 (test) |
| [B-007](01.legs-backlog/B-007-whole-list-patch-after-an-item.md) | Whole-list PATCH after an item delete in one batch is `set_twice` | parked (kept; see also B-072) |
| [B-008](01.legs-backlog/B-008-long-tsig-algorithm-form-outside-the.md) | Long TSIG algorithm form outside the OpenAPI enum | done in leg-12 (documented as read-back only) |
| [B-009](01.legs-backlog/B-009-reservation-mac-hardware-round-trip.md) | Reservation `mac`/`hardware` round trip | done in leg-12 (documented only, Dan) |
| [B-010](01.legs-backlog/B-010-newserver-mutates-the-caller-s-draft.md) | `NewServer` mutates the caller's `*draft.Pipeline` | dropped (leg 12: intended, documented) |
| [B-011](01.legs-backlog/B-011-haskind-onlyhashes-duplicated.md) | `hasKind` / `onlyHashes` duplicated | done in leg-12 |
| [B-012](01.legs-backlog/B-012-reorder-commentcheck-after-render-compare.md) | Reorder `commentCheck` after `render.Compare` | done in leg-12 (structure first) |
| [B-013](01.legs-backlog/B-013-secretchanges-with-duplicate-key-declarations.md) | `SecretChanges` with duplicate key declarations | parked |
| [B-014](01.legs-backlog/B-014-group-id-carry-limit-on-reconcile.md) | Group ID carry limit on reconcile | parked |
| [B-015](01.legs-backlog/B-015-shared-network-post-parent-is-read.md) | Shared-network POST `parent` is read-only | parked |
| [B-016](01.legs-backlog/B-016-shared-network-names-matched-case-insensitively.md) | Shared-network names matched case-insensitively | parked |
| [B-017](01.legs-backlog/B-017-fixed-addresses-is-ipv4-only.md) | `fixed_addresses` is IPv4-only | parked |
| [B-018](01.legs-backlog/B-018-named-and-read-only-api-tokens.md) | Named and read-only API tokens | parked |
| [B-019](01.legs-backlog/B-019-mtls.md) | mTLS | parked |
| [B-020](01.legs-backlog/B-020-one-draft-vs-several-named-drafts.md) | One draft vs several named drafts | parked |
| [B-021](01.legs-backlog/B-021-reconcile-has-no-rebase-three-way.md) | Reconcile has no rebase / three-way merge | parked |
| [B-022](01.legs-backlog/B-022-server-auditfailures-exposed-nowhere.md) | `Server.AuditFailures` exposed nowhere | parked |
| [B-023](01.legs-backlog/B-023-audit-backlog-may-prune-only-partly.md) | Audit backlog may prune only partly per sweep | parked |
| [B-024](01.legs-backlog/B-024-helper-log-line-cut-can-leave.md) | Helper log line cut can leave part of a raw secret unmasked (M3) | parked |
| [B-025](01.legs-backlog/B-025-dhcpd-test-failed-e2e-case.md) | `dhcpd_test_failed` e2e case | parked |
| [B-026](01.legs-backlog/B-026-semantic-drift-depends-on-importer-and.md) | Semantic drift depends on importer and `equiv` fidelity | parked |
| [B-027](01.legs-backlog/B-027-audit-401-flood-and-audit-retention.md) | Audit 401 flood and audit retention | done in leg-08c |
| [B-028](01.legs-backlog/B-028-pipeline-deploy-setbase-deployments-backups-base.md) | `Pipeline.Deploy` / `SetBase`, `deployments`, `backups`, base move on deploy | done in leg-08b |
| [B-029](01.legs-backlog/B-029-6a-carries-to-6b-mac-fields.md) | 6a carries to 6b (MAC fields beyond ethernet, comment anchors for the first item of a region, `SecretChanges` on key writes, secret-changed beyond global keys) | done in leg-06b / leg-07a |
| [B-030](01.legs-backlog/B-030-6b-carries-to-leg-7.md) | 6b carries to leg 7 | done in leg-07a |
| [B-031](01.legs-backlog/B-031-8a-notes-for-8b-helper-rw.md) | 8a notes for 8b (helper, `rw` config mount, drift reuse of `GET /v1/live`, "not yet installed" vs drift) | done in leg-08b / leg-08c |
| [B-032](01.legs-backlog/B-032-reconcile-after-a-restore-deploy-unrecorded.md) | Reconcile after a restore (`deploy_unrecorded`, step `rollback`) | done in leg-08c |
| [B-066](01.legs-backlog/B-066-removing-a-define-parameter-the-body.md) | Removing a define parameter the body still reads is accepted | done in leg-07b (Dan: API refuses, importer warns; aeaba4f) |
| [B-067](01.legs-backlog/B-067-semverdict-never-asserts-a-warning-fires.md) | `semVerdict` never asserts a Warning fires | done in leg-12 (`semWarn` two-way pin) |
| [B-068](01.legs-backlog/B-068-plan-time-decode-of-model-independent.md) | Plan-time decode of model-independent expression errors | parked |
| [B-069](01.legs-backlog/B-069-an-on-define-patch-re-parses.md) | An on/define PATCH re-parses nested statements when events/params did not change | parked |
| [B-070](01.legs-backlog/B-070-nested-re-check-on-an-on.md) | Nested re-check on an on/define header change covers only nested if/switch statements | parked |
| [B-071](01.legs-backlog/B-071-expression-node-cap-skips-the-text.md) | Expression node cap skips the text form | parked |
| [B-072](01.legs-backlog/B-072-pool-create-option-put-on-it.md) | Pool create + option PUT on it in one batch is `set_twice` | done in leg-13b (create then edit one new entity in one batch accepted) |
| [B-073](01.legs-backlog/B-073-warnings-repeat-on-every-write.md) | Warnings repeat on every write | done, leg 16a (2026-12-12): every kind came from the retired checks |
| [B-074](01.legs-backlog/B-074-leg-9a-profile-api-polish.md) | Leg 9a profile API polish | parked |
| [B-075](01.legs-backlog/B-075-record-only-polish.md) | Record-only polish | parked |
| [B-093](01.legs-backlog/B-093-patch-with-an-unchanged-name-summarises.md) | PATCH with an unchanged name summarises as "rename a to a" | done in leg-25 (PR #220) |
| [B-096](01.legs-backlog/B-096-lone-post-of-a-shared-network.md) | Lone POST of a shared network or failover peer asserted only via batch | dropped (leg-25 decision 9: a lone 201 cannot happen) |
| [B-098](01.legs-backlog/B-098-effect-and-anchor-label-polish.md) | Effect and anchor label polish | done in leg-25 (rest closed, leg-25 decision 9; PR #220) |
| [B-099](01.legs-backlog/B-099-added-effects-of-creates-without-an.md) | `added` effects of creates without an id get a fresh id per run | dropped (leg-25 decision 9: explained in the OpenAPI text, PR #220) |
| [B-100](01.legs-backlog/B-100-reference-effects-for-holders-with-no.md) | Reference effects for holders with no entity id | dropped (leg 24: label only, too rare) |
| [B-129](01.legs-backlog/B-129-wrong-kind-read-only-codes-are.md) | `wrong_kind` / `read_only` codes are mixed | done in leg-24 (PR #174, 2026-12-22) |
| [B-130](01.legs-backlog/B-130-case-only-rename-leaves-ddns-hostname.md) | Case-only rename leaves `ddns-hostname` in the old case | done in leg-24 (PR #173, 2026-12-22) |
| [B-131](01.legs-backlog/B-131-ddns-hostname-test-gaps.md) | `ddns_hostname` test gaps | done in leg-24 (PR #174, 2026-12-22) |
| [B-163](01.legs-backlog/B-163-a-failed-leases-nudge-is-not.md) | A failed leases nudge is not retried | dropped (leg-25 decision 9: the safety-net read covers it) |
| [B-164](01.legs-backlog/B-164-leases-nudge-logs-a-read-error.md) | Leases nudge logs a read error at Info | done in leg-25 (PR #219) |
| [B-165](01.legs-backlog/B-165-replayed-dhcpd-started-events-nudge-mooring.md) | Replayed `dhcpd-started` events nudge mooring-leases | dropped (Dan, 2026-12-23: one harmless extra read) |
| [B-192](01.legs-backlog/B-192-leg-24-review-minors.md) | Leg 24 review minors | done in leg-25 (rest closed, leg-25 decision 9; PR #220) |
| [B-194](01.legs-backlog/B-194-stale-openapi-summaries-by-name.md) | OpenAPI summaries still say "by name" | done in leg-25 (PR #220) |
| [B-195](01.legs-backlog/B-195-nested-create-into-an-empty-switch-branch.md) | A nested block cannot be added to an empty switch branch | done (PR #222, 2026-12-23) |
| [B-196](01.legs-backlog/B-196-leg-25-review-minors.md) | Leg 25 review minors | parked |
| [B-203](01.legs-backlog/B-203-durable-operations.md) | Durable operations: lifecycle, deployments, batches | done in leg-32 |
| [B-204](01.legs-backlog/B-204-leg-29a-review-minors.md) | Leg 29a review minors | parked |
| [B-205](01.legs-backlog/B-205-leg-29b-review-minors.md) | Leg 29b minors | parked |
| [B-206](01.legs-backlog/B-206-leg-30-review-minors.md) | Leg 30 minors | parked |
| [B-207](01.legs-backlog/B-207-leg-31-review-minors.md) | Leg 31 minors | parked |
| [B-208](01.legs-backlog/B-208-dbos-status-view.md) | A read-only view of the DBOS status | done in leg-33 |
| [B-209](01.legs-backlog/B-209-leg-32-review-minors.md) | Leg 32 minors | parked |
| [B-210](01.legs-backlog/B-210-leg-33-review-minors.md) | Leg 33 minors | parked |

## Conf and semantics

| ID | Title | Status |
| --- | --- | --- |
| [B-033](01.legs-backlog/B-033-branch-fix-param-expressions-server-parameter.md) | Branch `fix/param-expressions`: server-parameter `= expression` form | done in leg-15a (2026-12-10) |
| [B-034](01.legs-backlog/B-034-ddns-txt-dns-test-and-the.md) | `ddns-txt` DNS test and the import decision | parked (open question) |
| [B-035](01.legs-backlog/B-035-after-a-block.md) | `};` after a block | parked |
| [B-036](01.legs-backlog/B-036-neutral-package-for-pos-error.md) | Neutral package for `Pos`/`Error` | done in leg-02 (`internal/conf/pos`) |
| [B-037](01.legs-backlog/B-037-catalogue-housekeeping.md) | Catalogue housekeeping | parked |
| [B-038](01.legs-backlog/B-038-corpus-coverage-gaps.md) | Corpus coverage gaps | parked |
| [B-039](01.legs-backlog/B-039-dhcpv6.md) | DHCPv6 | parked |
| [B-040](01.legs-backlog/B-040-execute-as-an-explicit-feature.md) | `execute` as an explicit feature | parked |
| [B-041](01.legs-backlog/B-041-leg-2-to-4-carries-into.md) | Leg 2 to 4 carries into leg 5 (group-only-hosts no-effect, `authoritative` in a group, global-only `lease-id-format`/`db-time-format`, contradictory pairs, conditional reporting, harmful-but-sent options, expression re-parse and printer, Allman comment anchoring) | done in leg-05a / leg-05b |
| [B-042](01.legs-backlog/B-042-anonymous-group-pool-keys-ordinal-paths.md) | Anonymous Group/Pool keys; ordinal paths are not identifiers | done in leg-06a / 06b / 07a |
| [B-043](01.legs-backlog/B-043-vendor-option-space-site-option-space.md) | `vendor-option-space` / `site-option-space` declared-space check | dropped |
| [B-044](01.legs-backlog/B-044-l3-reference-check-for-omapi-key.md) | L3 reference check for `omapi-key` | dropped |
| [B-045](01.legs-backlog/B-045-zone-with-no-servers-on-import.md) | Zone with no servers on import | dropped |
| [B-126](01.legs-backlog/B-126-effective-pool-for-a-shared-network.md) | `Effective(pool)` for a shared-network pool sees sibling subnets | dropped (leg 24: not a bug, pinned by a test; limits in B-191) |
| [B-127](01.legs-backlog/B-127-s-computed-param-noise.md) | `S-computed-param` noise | done in leg-24 (PR #175, 2026-12-22) |
| [B-191](01.legs-backlog/B-191-pool-judged-by-one-subnet-and-any-name.md) | A pool is judged by one subnet and by any name | parked |

## Deploy and ops

| ID | Title | Status |
| --- | --- | --- |
| [B-046](01.legs-backlog/B-046-merges-pending-in-order.md) | Merges pending, in order | done (2026-12-01) |
| [B-047](01.legs-backlog/B-047-ns10-upgrade-from-8b-to-8c.md) | ns10 upgrade from 8b to 8c | done (2026-12-01) |
| [B-048](01.legs-backlog/B-048-mooring-target-stop-s-on-ns10.md) | `MOORING_TARGET_STOP_S` on ns10 is 2; cleaner fix is `init: true` | parked |
| [B-049](01.legs-backlog/B-049-postgres-as-a-second-store-dialect.md) | Postgres as a second store dialect | parked |
| [B-050](01.legs-backlog/B-050-clustering-replication.md) | Clustering / replication | parked |
| [B-051](01.legs-backlog/B-051-ddns-feedback-is-pull-only.md) | DDNS feedback is pull only | done in leg-15b3 |
| [B-065](01.legs-backlog/B-065-confirm-first-hand-install-no-longer.md) | Confirm: first hand install no longer required before the first deployment | done (confirmed by Dan 2026-12-01) |
| [B-052](01.legs-backlog/B-052-reconciled-hand-layout-stays-on-ns10.md) | Reconciled hand layout stays on ns10 until the next deployment | parked |
| [B-132](01.legs-backlog/B-132-dhcpd-log-parsing-edges.md) | dhcpd log parsing edges | done in leg-21d (PR #150, 2026-12-22); the newline in DDNS lines → B-187 |
| [B-133](01.legs-backlog/B-133-spool-edges.md) | Spool edges | done in leg-21c (PR #147, 2026-12-22) |
| [B-134](01.legs-backlog/B-134-follower-edges.md) | Follower edges | done in leg-21c (PR #147, 2026-12-22); the stall skip of the real-Docker test accepted |
| [B-135](01.legs-backlog/B-135-helper-health-beyond-sockets.md) | Helper health beyond sockets | done in leg-20 (PR #110, 2026-12-18): Docker or target unreachable; wedged follower → B-181 |
| [B-136](01.legs-backlog/B-136-event-publisher-test-gaps.md) | Event publisher test gaps | done in leg-21d (PR #150, 2026-12-22) |
| [B-137](01.legs-backlog/B-137-corrupt-cursor-or-spool-crash-loops.md) | Corrupt cursor or spool crash-loops the publisher | done in leg-20 (PR #110, 2026-12-18) |
| [B-138](01.legs-backlog/B-138-dhcpd-nak-and-uid-duplicate-lines.md) | dhcpd NAK and uid-duplicate lines as events | dropped |
| [B-139](01.legs-backlog/B-139-helper-spool-reset-past-the-api.md) | Helper spool reset past the API cursor skips events silently | done in leg-20 (PR #110, 2026-12-18) |
| [B-140](01.legs-backlog/B-140-flaky-dhcpevent-timing-tests.md) | Flaky dhcpevent timing tests | done (PR #105, issue #77, 2026-12-18) |
| [B-141](01.legs-backlog/B-141-recreated-container-two-overlapping-gaps.md) | Recreated container: two overlapping gaps | done in leg-20 (PR #110, 2026-12-18) |
| [B-142](01.legs-backlog/B-142-event-store-edges.md) | Event store edges | done in leg-21 (retention PR #116, 2026-12-18; the rest PR #147, 2026-12-22) |
| [B-143](01.legs-backlog/B-143-gate-and-subscriber-edges.md) | Gate and subscriber edges | done in leg-21d (PR #150, 2026-12-22); earlier parts in leg 20 and 21c; the OnDeployEnd order accepted |
| [B-144](01.legs-backlog/B-144-15b-2-test-gaps.md) | 15b-2 test gaps | done in leg-21d (PR #150, 2026-12-22); `retry_in` in leg 21c; `serve` defer order accepted |
| [B-146](01.legs-backlog/B-146-events-mac-filter-is-case-sensitive.md) | Events MAC filter is case-sensitive | done in leg-21 |
| [B-147](01.legs-backlog/B-147-15b-3-web-and-api-minors.md) | 15b-3 web and API minors | done in leg-21d (PR #150, 2026-12-22); web parts in legs 22a and 22c |
| [B-148](01.legs-backlog/B-148-15b-3-test-gaps.md) | 15b-3 test gaps | done in leg-21d (PR #150, 2026-12-22); web parts in leg 22c |
| [B-149](01.legs-backlog/B-149-restore-as-draft-brings-no-comments.md) | Restore-as-draft brings no comments back | done in leg-21 |
| [B-150](01.legs-backlog/B-150-history-gaps-are-only-logged.md) | History gaps are only logged | done in leg-21 |
| [B-151](01.legs-backlog/B-151-15c-minors.md) | 15c minors | done in leg-21d (PR #150, 2026-12-22); the rest in leg 21b (PR #117) |
| [B-152](01.legs-backlog/B-152-15d-minors-core.md) | 15d minors (core) | done in leg-25 (rest closed, leg-25 decision 9; PR #218) |
| [B-153](01.legs-backlog/B-153-15d-minors-store-api-web-e2e.md) | 15d minors (store, API, web, e2e) | done in leg-18b |
| [B-159](01.legs-backlog/B-159-15e-residuals-engine-recorder.md) | 15e residuals (engine, recorder) | done in leg-18b |
| [B-160](01.legs-backlog/B-160-outage-table-can-grow.md) | Outage table can grow | done in leg-18a |
| [B-161](01.legs-backlog/B-161-15e-minors-store-api-web-e2e.md) | 15e minors (store, API, web, e2e, tests) | done in leg-18b |
| [B-162](01.legs-backlog/B-162-no-op-settings-save-is-logged.md) | No-op settings save is logged as a change | done in leg-18a |
| [B-170](01.legs-backlog/B-170-tight-append-loop-disk-speed.md) | TestServerTightAppendLoop depends on disk sync speed | done (PR #105, issue #77, 2026-12-18) |
| [B-175](01.legs-backlog/B-175-per-host-race-leaves-deletions-in-draft.md) | Per-host deletion race leaves deletions in the draft | done in leg-18b |
| [B-176](01.legs-backlog/B-176-outage-compaction-delay-start-only.md) | Outage compaction delays deletion, runs at start only | done in leg-18b |
| [B-178](01.legs-backlog/B-178-17d-review-minors.md) | 17d review minors | done in leg-25 (PR #217) |
| [B-179](01.legs-backlog/B-179-e2e-failures-96-97.md) | Two end-to-end failures (#96, #97) | done (PRs #106, #107; #97 on ns10 2026-12-18) |
| [B-181](01.legs-backlog/B-181-wedged-follower-stream-detection.md) | Wedged follower/stream detection | done in leg-26 (PR #228, 2026-12-24) |
| [B-197](01.legs-backlog/B-197-leg-26-review-minors.md) | Leg 26 review minors | parked |
| [B-198](01.legs-backlog/B-198-deployment-pages-and-retention.md) | Deployments pages, preserved copies and retention | done in leg-27 (PRs #232, #233, #238, 2026-12-24) |
| [B-199](01.legs-backlog/B-199-leg-27-review-minors.md) | Leg 27 review minors | parked |
| [B-200](01.legs-backlog/B-200-clean-up-with-a-clock-far-ahead.md) | A clean-up with the clock far ahead removes every deployment | done 2026-12-24 (PR #245) |
| [B-201](01.legs-backlog/B-201-deployment-details.md) | Deployment details: path, file and differences | done in leg-28 (PR #243, 2026-12-24) |
| [B-202](01.legs-backlog/B-202-leg-28-review-minors.md) | Leg 28 review minors | parked |
| [B-182](01.legs-backlog/B-182-leg-20-review-minors.md) | Leg 20 review minors | done in leg-21c (PR #147, 2026-12-22) |
| [B-186](01.legs-backlog/B-186-dhcpsub-tests-race-on-the-back-off.md) | dhcpsub tests race on the back-off variables | done in leg-21d (PR #150, 2026-12-22) |
| [B-187](01.legs-backlog/B-187-client-name-can-forge-log-lines.md) | A client name with a newline can forge dhcpd log lines | done (PR #182, 2026-12-23) |
| [B-190](01.legs-backlog/B-190-foreign-peer-refusal-can-be-a-broken-pipe.md) | A refused helper peer can see a broken pipe | done in leg-25 (PR #215) |
| [B-145](01.legs-backlog/B-145-15b-2-residuals.md) | 15b-2 residuals | done in leg-21c (PR #147, 2026-12-22); the ctime case accepted |

## ns10

| ID | Title | Status |
| --- | --- | --- |
| [B-155](01.legs-backlog/B-155-first-real-dns-write-before-turning.md) | First real DNS write before turning writes on | done (2026-12-11: writes on; the live sweep wrote 42 records and overwrote `xboxswired` .25 → .5 against Technitium; leg-15d §5) |
| [B-156](01.legs-backlog/B-156-review-15-unattributed-dns-leftovers-on.md) | Review 15 unattributed DNS leftovers on ns10 | done (2026-12-12, Dan: all 14 remaining removed through `POST /v1/dns/findings/{id}/remove`; the `xboxswired` PTR was already gone; a full sweep then showed 0 open findings) |
| [B-158](01.legs-backlog/B-158-technitium-settings-for-mooring.md) | Technitium settings for Mooring | done (2026-12-11, Dan) |
| [B-053](01.legs-backlog/B-053-test-host-mooring-test-imaginary-on.md) | Test host `mooring-test-imaginary` on ns10 | open |
| [B-076](01.legs-backlog/B-076-deploy-leg-9a-to-ns10-and.md) | Deploy leg 9a to ns10 and set the ranges | done (2026-12-03: ns10 on c066f02, MOORING_PROFILE=ns10, ranges deployed record-only) |
| [B-054](01.legs-backlog/B-054-dhcpd-conf-permissions-on-ns10.md) | `dhcpd.conf` permissions on ns10 | done (2026-11-29) |
| [B-055](01.legs-backlog/B-055-isc-dhcp-config-location.md) | isc-dhcp config location | parked |
| [B-056](01.legs-backlog/B-056-leg-9-ns10-site-profile.md) | Leg 9: ns10 site profile | 9a done in leg-09a; 9b done in leg-9b (merged and deployed 2026-12-05) |
| [B-057](01.legs-backlog/B-057-leg-11-cut-over.md) | Leg 11: cut-over | open (planned as a distant leg, Dan 2026-12-12) |
| [B-101](01.legs-backlog/B-101-prune-ns10-backups-and-old-images.md) | Prune ns10 backups and old images | done 2026-12-05 (kept data.bak-d7fe883, .env.d7fe883, d7fe883 images) |
| [B-103](01.legs-backlog/B-103-retire-the-pair-era-ns10-checks.md) | Retire the pair-era ns10 checks | done, leg 16a (2026-12-12) |
| [B-128](01.legs-backlog/B-128-ns10-dns-lifecycle-checks-edges.md) | ns10 DNS-lifecycle checks: edges | done in leg-24 (PR #176, 2026-12-22) |
| [B-189](01.legs-backlog/B-189-address-outside-every-subnet-is-a-500.md) | Reserving an address outside every subnet answers 500 | done (PR #180, 2026-12-23) |

## Client and UI

| ID | Title | Status |
| --- | --- | --- |
| [B-058](01.legs-backlog/B-058-front-end-web-ui.md) | Front end (web UI) | promoted to leg-10a–10d |
| [B-059](01.legs-backlog/B-059-leg-10-moor-client.md) | Leg 10: `moor` client | parked |
| [B-077](01.legs-backlog/B-077-expired-sessions-are-never-pruned.md) | Expired sessions are never pruned | done in leg-25 (PR #219) |
| [B-078](01.legs-backlog/B-078-dry-run-polish.md) | Dry-run polish | parked |
| [B-079](01.legs-backlog/B-079-deploy-leg-10a-to-ns10.md) | Deploy leg 10a to ns10 | done (2026-12-03, 10a–10c on ns10 at 7436c77) |
| [B-080](01.legs-backlog/B-080-sveltekit-route-announcer-trips-the-csp.md) | SvelteKit route announcer trips the CSP | done 2026-12-21 (leg 22c, PR #139) |
| [B-081](01.legs-backlog/B-081-deploy-result-wording.md) | Deploy result wording | done 2026-12-21 (leg 22c, PR #139) |
| [B-082](01.legs-backlog/B-082-static-asset-serving-polish.md) | Static asset serving polish | done 2026-12-21 (leg 22c, PR #139) |
| [B-083](01.legs-backlog/B-083-general-answer-schema-openapi-test.md) | General "answer ⊆ schema" OpenAPI test | done 2026-12-21 (leg 22c, PR #139); lists without test data → B-183 |
| [B-084](01.legs-backlog/B-084-gate-schema-check-compares-to-the.md) | Gate schema check compares to the index | done 2026-12-21 (leg 22c, PR #139) |
| [B-085](01.legs-backlog/B-085-subnet-answer-carries-its-key-e2e.md) | Subnet answer carries its key; e2e on a reused stack | done 2026-12-21 (leg 22c, PR #139) |
| [B-086](01.legs-backlog/B-086-key-zone-in-one-batch.md) | Key + zone in one batch | done 2026-12-21 (leg 22d, PR #141) |
| [B-087](01.legs-backlog/B-087-attribute-l3-findings-to-batch-steps.md) | Attribute L3 findings to batch steps | done 2026-12-21 (leg 22d, PR #141) |
| [B-088](01.legs-backlog/B-088-render-setrenderhook-is-exported.md) | `render.SetRenderHook` is exported | dropped (Dan, 2026-12-23: a test seam, production never calls it) |
| [B-089](01.legs-backlog/B-089-model-newblockid-panics-on-an-unknown.md) | `model.NewBlockID` panics on an unknown kind | dropped (Dan, 2026-12-23: unreachable, the kind is validated first) |
| [B-090](01.legs-backlog/B-090-entity-ids-in-the-api-leg.md) | Entity ids in the API (leg 13b) | done in leg-13b (ns10 af813f6, 2026-12-05; 13c marker deployment done) |
| [B-091](01.legs-backlog/B-091-bugs-and-ui-fixes-from-first.md) | Bugs and UI fixes from first use of the web UI | done (2026-12-04, ns10 at 20fc479) |
| [B-092](01.legs-backlog/B-092-read-only-leases-view-per-subnet.md) | Read-only leases view per subnet | promoted to leg-9b |
| [B-094](01.legs-backlog/B-094-openapi-fetch-percent-encodes-in-typed.md) | openapi-fetch percent-encodes `=` in typed path params | done 2026-12-21 (leg 22b, PR #137) |
| [B-097](01.legs-backlog/B-097-a-queued-key-create-carries-no.md) | A queued key create carries no secret | done 2026-12-21 (leg 22d, PR #141) |
| [B-104](01.legs-backlog/B-104-truncated-snapshot-leaves-subnet-ids.md) | Truncated snapshot leaves subnet ids | done in leg-25 (PR #219) |
| [B-105](01.legs-backlog/B-105-lease-sync-bookkeeping.md) | Lease sync bookkeeping | done in leg-25 (PR #219) |
| [B-106](01.legs-backlog/B-106-shared-socket-listen-helper.md) | Shared socket listen helper | done in leg-23b (PR #161, 2026-12-22) |
| [B-107](01.legs-backlog/B-107-grid-polish.md) | Grid polish | done 2026-12-21 (leg 22c, PR #139); large subnets show counts, no drawn summary (ruling 22-16) |
| [B-108](01.legs-backlog/B-108-reserve-device-re-seed-keeps-only.md) | Reserve device: re-seed keeps only name and MAC | done 2026-12-21 (leg 22a, PR #131) |
| [B-109](01.legs-backlog/B-109-subnet-ranges-panel-leg-14b.md) | Subnet ranges panel (leg 14b) | done in leg-14b |
| [B-110](01.legs-backlog/B-110-drift-watch-and-drift-aware-writes.md) | Drift watch and drift-aware writes (leg 14a) | done in leg-14a |
| [B-111](01.legs-backlog/B-111-leases-watcher-polling.md) | Leases watcher polling | done, leg 16b (2026-12-12): API triggers the reads; 5-min safety net kept |
| [B-112](01.legs-backlog/B-112-drift-overlap-with-the-draft-itself.md) | Drift overlap with the draft itself: no way-out hint | done in leg-14b |
| [B-113](01.legs-backlog/B-113-event-stream-outlives-its-session.md) | Event stream outlives its session | done in leg-19 (PR #104, 2026-12-18) |
| [B-114](01.legs-backlog/B-114-drift-events-pruning-and-atomic-record.md) | `drift_events` pruning and atomic record+resolve | done in leg-25 (PR #219) |
| [B-115](01.legs-backlog/B-115-batch-body-decoded-twice-legacy-name.md) | Batch body decoded twice; legacy name paths in opEntity | done in leg-23b (PR #161, 2026-12-22) |
| [B-116](01.legs-backlog/B-116-filewatch-rearmed-does-not-refresh-last.md) | filewatch: `Rearmed` does not refresh `last` | done in leg-15b3 |
| [B-117](01.legs-backlog/B-117-drift-watch-a-failed-start-up.md) | Drift watch: a failed start-up check is not retried | done in leg-14b |
| [B-118](01.legs-backlog/B-118-stage-skips-the-batch-s-base.md) | Stage skips the batch's base-id check | done in leg-23a (PR #156, issue #153, 2026-12-22) |
| [B-119](01.legs-backlog/B-119-stage-stale-etag-with-an-invalid.md) | Stage: stale ETag with an invalid batch answers 422, not 412 | done in leg-23a (PR #155, issue #152, 2026-12-22) |
| [B-120](01.legs-backlog/B-120-stage-applies-steps-0-step-only.md) | Stage applies steps 0..step only | done in leg-23a (PR #157, issue #154, 2026-12-22) |
| [B-121](01.legs-backlog/B-121-ranges-panel-does-not-refresh-on.md) | Ranges panel does not refresh on drift or draft change | done in leg-15b3 |
| [B-122](01.legs-backlog/B-122-ranges-panel-overlapping-loads-and-a.md) | Ranges panel: overlapping loads and a thrown Stage | done 2026-12-21 (overlapping loads in leg-15b3; thrown Stage in leg 22a, PR #127) |
| [B-123](01.legs-backlog/B-123-dhcpd-load-check-false-stale-and.md) | dhcpd load check: false `stale` and a missed edit | done in leg-24 (PR #177, 2026-12-22) |
| [B-124](01.legs-backlog/B-124-restart-dhcpd-from-the-web.md) | Restart dhcpd from the web | done in leg-15b3 |
| [B-125](01.legs-backlog/B-125-ns10-c3-refusal-does-not-say.md) | ns10-C3 refusal does not say where | done in leg-15b3 |
| [B-166](01.legs-backlog/B-166-ui-redesign.md) | UI redesign | promoted to leg-17a–17e |
| [B-167](01.legs-backlog/B-167-17a-review-minors.md) | Leg 17a review minors | done in leg-17b |
| [B-168](01.legs-backlog/B-168-blocks-editor.md) | Blocks editor in the UI | done 2026-12-22 (leg 22f, PR #145) |
| [B-169](01.legs-backlog/B-169-17b-review-minors.md) | Leg 17b review minors | done 2026-12-21 (leg 22e, PR #143) |
| [B-171](01.legs-backlog/B-171-17b-pages-on-entitypage.md) | Move the 17b entity pages onto EntityPage | done 2026-12-21 (leg 22b, PR #137) |
| [B-172](01.legs-backlog/B-172-17b2-review-minors.md) | Leg 17b2 review minors | done 2026-12-21 (leg 22b, PR #137) |
| [B-173](01.legs-backlog/B-173-17c1-review-minors.md) | Leg 17c1 review minors | done (22e part, PR #143; the rest closed, leg-25 decision 9) |
| [B-174](01.legs-backlog/B-174-17c2-review-minors.md) | Leg 17c2 review minors | done 2026-12-21 (leg 22e, PR #143) |
| [B-180](01.legs-backlog/B-180-event-stream-dead-on-non-401.md) | Event stream closed for good on a non-401 error | done 2026-12-21 (leg 22a, PR #129) |
| [B-183](01.legs-backlog/B-183-schema-test-thin-coverage.md) | Schema test sees many lists empty | done in leg-25 (three lists, the rest closed, decision 11; PR #220) |
| [B-184](01.legs-backlog/B-184-22d-review-minors.md) | Leg 22d review minors (batch) | done in leg-25 (rest closed, leg-25 decision 9; PR #220) |
| [B-185](01.legs-backlog/B-185-22f-review-minors.md) | Leg 22f review minors (blocks editor) | done in leg-25 (PRs #216, #220) |
| [B-212](01.legs-backlog/B-212-pages-on-every-list.md) | Pages on every long list | done in leg-34 |
| [B-213](01.legs-backlog/B-213-leg-34-minors.md) | Leg 34 minors | parked |

## Process

| ID | Title | Status |
| --- | --- | --- |
| [B-060](01.legs-backlog/B-060-leg-7b-task-6-slimmed-no.md) | Leg 7b Task 6 slimmed: no Postman update for 7b | dropped (for 7b) |
| [B-061](01.legs-backlog/B-061-top-level-readme-md-is-stale.md) | Top-level `README.md` is stale | done in leg-07b |
| [B-062](01.legs-backlog/B-062-leg-7b-notes-5-and-6.md) | Leg 7b notes §5 and §6 unwritten | done in leg-07b |
| [B-063](01.legs-backlog/B-063-licence-and-public-private-repo.md) | Licence and public/private repo | parked |
| [B-064](01.legs-backlog/B-064-the-name.md) | The name | parked |
| [B-095](01.legs-backlog/B-095-legacy-api-tests-run-through-a.md) | Legacy API tests run through a name→id path translation | done in leg-23c (PR #163, 2026-12-22) |
| [B-102](01.legs-backlog/B-102-subagent-habits-to-correct-in-briefs.md) | Subagent habits to correct in briefs | done (PR #184, 2026-12-23) |
| [B-154](01.legs-backlog/B-154-flaky-testservertightappendloop.md) | Flaky `TestServerTightAppendLoop` | done (PR #105, issue #77, 2026-12-18) |
| [B-157](01.legs-backlog/B-157-53-minors.md) | #53 minors | done in leg-18b |
| [B-177](01.legs-backlog/B-177-build-output-not-gitignored.md) | `cmd/mooring-api/mooring-api` is not gitignored | done in leg-25 (PR #220) |
| [B-188](01.legs-backlog/B-188-leg-23-test-minors.md) | Leg 23 test minors | done in leg-25 (PR #220) |
| [B-193](01.legs-backlog/B-193-moor-sh-gate-misses-dns-and-settings.md) | `moor.sh` does not gate DNS and settings writes | done in leg-25 (PR #220) |
| [B-211](01.legs-backlog/B-211-faster-api-tests.md) | Faster API tests | open |
