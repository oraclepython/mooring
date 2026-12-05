# Subnet ranges panel: working notes (2026-12-05)

Status: **brainstorming, not an approved design.** Points collected with Dan
so far; paused to discuss the automated drift check, then resumed.

## 1. Trigger

Dan moved the 192.168.40.0/24 pool to .112–.253 in the web UI and got
`422 ns10-C3 … Pool#0/Range#0: pool or subnet range overlaps the
reservation range`. Cause: the ns10 site profile holds, per subnet, a
`static_range` (.2–.19) and a `reservation_range` (.20–.150) that are not in
`dhcpd.conf` and are not shown or editable anywhere in the web UI (planned
for leg 10d, "site profile (ranges)"). The fix today is a curl `PUT
/v1/profile/subnets/{id}` (shrink reservation to .20–.111; highest existing
reservation is .105), then re-apply the pool.

## 2. What Dan wants (his words, condensed)

- Adjust static, reservation and pool ranges through the GUI.
- **One panel showing all ranges** of a subnet; each range **edited
  individually**.
- **Each individual edit is staged** (goes into the batch).
- The steps in the batch are **correctly ordered from an operations-semantic
  point of view**.
- **Batch testing refuses overlapping ranges** and checks for it.
- Meaningless IPs in a pool (or any range) edit are **caught before the edit
  is saved and placed in the batch**.
- **All checks are performed by the backend**, none by the front end.

## 3. Findings (code as of main 9cca3d7)

- API: `GET`/`PUT`/`DELETE /v1/profile/subnets/{id}` (body `static_range`,
  `reservation_range`, "a.b.c.d-e.f.g.h"). The batch already accepts
  `/v1/profile` write paths (`internal/api/batch.go`).
- Batch semantics: every step is applied in order to a scratch copy, then L3
  and the profile checks (C3 included) run **once on the final state**
  (`composeBatch`). So step order cannot cause a false overlap; order only
  matters for dependencies (create before reference), which the backend
  already enforces.
- **Add to batch runs no backend check today** (`AddToBatch.svelte` only
  queues in the browser store); bad values surface only at batch test.
- Pool PATCH/POST defers overlaps and "range outside its subnet" to L3
  (`internal/api/pools.go`), so a single-step check must run the relevant
  checks itself rather than rely on the edit refusing.
- The subnet page (`web/src/routes/subnets/[id]/+page.svelte`) already holds
  the address grid, leases view and the pools list.

## 4. Proposed design so far (Claude's proposal, not yet approved)

1. **Ranges panel on the subnet page**: static, reservation and every pool
   range as rows, with a strip of .1–.254 showing how they divide the
   subnet. Each row edited on its own; its only action is **Stage** (add to
   batch). No Apply on this panel — applying one row alone is what produced
   the C3 refusal.
2. **Stage asks the backend first**: a new backend check of the single step
   on its own — valid IPv4, low ≤ high, inside the subnet, not the network
   or broadcast address. Refused → error on that row, nothing queued.
3. **Overlap is the batch test's job**: it needs the whole set (a pool move
   overlaps until the reservation shrink is also staged). Staging does not
   refuse an overlap; batch test does (C3 on the final state), with the
   error on the step that caused it.
4. **All checks in the backend**; the panel only shows the answers.
5. Size: backend (step check) + front end (panel) → its own leg on its own
   branch, taken out of 10d's "site profile". Competes with B-103 / 10d for
   "next leg" (Dan picks).

Open: Dan to confirm the split "a step's own values at staging, overlap
between steps at batch test".

## 5. Checks run against the database, and drift

- Every check (staging, batch test, Apply) runs against Mooring's **draft**
  (last deployed revision + pending changes, in Mooring's database), never
  against the live `dhcpd.conf`. Static/reservation ranges exist only in the
  database.
- If someone hand-edits `dhcpd.conf` meanwhile (drift):
  1. Staging and batch test do **not** notice.
  2. Deploy does: step 2 (C11) compares the live file's SHA-256 with the
     last deployed revision → 409 with the semantic diff; nothing written.
     `GET /v1/drift` shows the same.
  3. `POST /v1/reconcile` imports the live file as the new deployed base;
     the draft is rebased if it still applies and L3 passes, else discarded
     with a report.
  4. The queued batch (browser) is pinned by `If-Match` to the draft it was
     built on; after a reconcile the next test gets 412 and is re-tested on
     the new base.
- **Gap**: a whole batch can be staged and tested on a stale base, and the
  user learns of it only at deploy — a silent failure under Dan's rule.
- Proposal: the staging check and batch test also check drift and carry a
  warning ("live dhcpd.conf has changed since the last deployment; these
  steps were checked against Mooring's copy; reconcile before deploying"),
  shown on the panel and the batch page.

Open: drift at staging — **warn** (proposal) or **refuse** until reconcile?

## 6. Next

Dan wants to discuss the **automated drift check** first; then resume at
the open points in §4 and §5.
