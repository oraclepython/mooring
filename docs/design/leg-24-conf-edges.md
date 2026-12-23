# Leg 24: conf and semantics edges — notes

Status: **done 2026-12-22**, on ns10 at 76e8e5c. Dan approved the [plan](../plans/leg-24-conf-edges.md) on 2026-12-22. Dan, 2026-12-22: "start N7".
Item: N7 (B-100, B-123, B-126, B-127, B-128, B-129, B-130, B-131).

## 1. Scope

Checks and labels that say something wrong, or say nothing, at the edges of the DNS and dhcpd-load logic. Out of scope: N9, any change to the
rendered file, ns10's configuration.

## 2. Findings (main e271bd0)

Read in the code and tried with throwaway tests; dhcpd 4.4.3-P1 (the pinned image) where it says so.

| Item | What is true today |
| --- | --- |
| B-123 | Half is gone: the 10 s grace was replaced by the `dhcpd-started` event in leg 15b-2. Still true: a chmod or an identical rewrite moves ctime, so the state is `stale` and the Overview says "restart needed". |
| B-126 | **Not a bug.** `Effective(pool)` takes only the subnet holding the pool's first range, not the siblings, and dhcpd does run that subnet's group first (`server/dhcp.c:2255-2258`). One limit: dhcpd accepts a pool with ranges in several subnets (`dhcpd -t`: rc 0), and Mooring then judges only the first. |
| B-127 | Confirmed: `ddns-updates off` with a computed `update-static-leases`, or the reverse, warns although DDNS is off either way. |
| B-128 | Confirmed by reading: a shared-network pool ignores a name inherited from global, a group or its subnet (one existing test expects this false warning); the host check ignores `ddns-updates off` and `update-static-leases`; a computed `ddns-updates` silences the pool check. |
| B-129 | An expression host refuses `ddns_hostname` with 422 `wrong_kind`. A `ddns-hostname` that is neither one text nor an expression cannot exist: the import and the statement routes refuse it. A number or array gives 400 `invalid_body`, as every text field does. |
| B-130 | The case in the entry works: `Host1` with the DNS name `Host1`, renamed `host1`, gives `host1`. The real gap: `Host2` with the DNS name `host2`, renamed `other`, keeps `host2`. |
| B-131 | Both true. The routes behave: 409 `exists` for the duplicate, 422 for text and expression together. |
| B-100 | Only an `omapi-key` statement can have a holder without an id. It is mislabelled only when a draft renames a key and also adds a second `omapi-key` statement. A label, no other effect. |

## 3. Decisions (Claude's calls, open to Dan's correction)

1. **B-130:** a DNS name equal to the old name **ignoring case** follows a rename (DNS names have no case). This changes 15a's "only an exactly
   equal value". A different name still stays.
2. **B-127:** a literal gate that is closed decides first ("DDNS off"); a computed gate counts only when the other one is open.
3. **B-128, pools:** every pool is judged by its effective values, shared-network pools too; `walk0` goes, and `semantic.Places` lists the
   shared networks. Finding ids stay the same. A computed `ddns-updates` counts as possibly on, so a missing name is reported.
4. **B-128, hosts:** no warning when a literal `ddns-updates` or `update-static-leases` keeps dhcpd from registering the host. Computed: warn.
   A host in no declared subnet: as today.
5. **B-126:** closed as not a bug, pinned by a test. The several-subnets limit is written in `PoolSubnet`'s comment and becomes a new parked entry.
6. **B-123:** Mooring remembers the SHA-256 of the file dhcpd loaded, in the `detail` of the stored `dhcpd-started` event: no migration, and that
   event is already kept for the whole run. It is taken when the event arrives and once at API start, and **only if** the file's ctime is not
   after the event, read before and after hashing. Later, a newer ctime with the same hash is `loaded`. Without a hash the state stays as today:
   `stale` when in doubt, never a false `loaded`. No polling.
7. **B-129:** the expression refusal gets its own code, 422 `set_by_expression`; `wrong_kind` keeps its two documented uses (400 for an id, 422 for
   a statement). The web shows the message and does not read the code. The generic 400 stays and gets a test.
8. **B-100:** dropped; the case is too rare for the code it needs.

## 4. Progress

See the [plan](../plans/leg-24-conf-edges.md).

## 5. Results

| Task | Built | PR |
| --- | --- | --- |
| 1 (B-130, #166) | `followRename` ignores case | #173 |
| 2 (B-127, #167) | a closed literal gate decides before a computed one; the desired DNS records are the same | #175 |
| 3 (B-128, B-126, #168) | one rule for every pool, hosts judged by their gates; `walk0` gone, ids unchanged; fix round: a gate off for some clients only (class, `if`) still warns | #176 |
| 4 (B-123, #169) | `NoteLoadedFile` stores the loaded file's hash; the drift view compares it, and guards against a write while it reads | #177 |
| 5 (B-129, B-131) | `set_by_expression`; tests for `exists`, text with expression, wrong JSON types | #174 |

Skipped: B-100 (decision 8). One review of the joined branches (1 Important, 5 Minor), one fix round (task 3). Gate (833 API tests) and full e2e
green on the joined code, which is the merged tree. Dispatches: sonnet 6 (and 1 resume), opus 0.

ns10 after the deploy: healthy, drift false, gate open, no WARN or ERROR, dhcpd not restarted, 0 warnings before and after, and the hash
stored at API start equals the live file's.

## 6. Notes for later legs

- `Effective` marks a computed parameter Conditional too. A switch that is Conditional is "possibly on", never off.
- A state that pairs a file's content with its ctime must read the ctime before **and** after the content.
- Two older bugs found on the way: #171 (B-189, waits for Dan) and #172 (B-190, a test that fails under load). Minors: B-191, B-192.

## 7. Decision log

1. Start, 2026-12-22, Dan: "start N7".
2. Plan, 2026-12-22, Dan: "approved, open pr when done, merge, deploy."
3. Automatic deletion of stale reservations, 2026-12-22, Dan: must not be enabled. It was on since 2026-12-12; `delete_enabled` was turned off on ns10 the same day, on his choice. Stale marking and tracking stay on.
4. Task 3, 2026-12-22, Claude (review): a conditional gate counts as possibly on, like a computed one; this completes decision 4.
5. Task 3, 2026-12-22, Claude: a `ddns-hostname` set only in a class or `if` counts as naming a shared-network pool, as it did for subnet pools (B-191).
6. Task 4, 2026-12-22, Claude: the drift view uses the live hash only if the ctime was the same before and after the read; this tightens decision 6.
