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

## 6. Automated drift check (discussed 2026-12-05)

Dan's worry: while he stages in the GUI, changes reach `dhcpd.conf` without
Mooring registering them, within a short, unspecified interval. Today drift
is computed only on request (deploy step 2, `GET /v1/drift` / `/v1/live`,
adopt, reconcile); nothing watches the file.

Dan's requirements: the automated check (1) catches that the `dhcpd.conf`
inode/file has been updated, and (2) triggers a full drift check with its
semantic parsing.

Proposal (Claude's, not contested so far):

- **Watch the config folder, not the file** (inotify on the `rw` mount):
  editors and Mooring's own install replace the inode by rename; a file
  watch goes silent after the first replace.
- **Debounce** (~2 s of quiet) before reading; a **fallback poll** (~60 s:
  inode, mtime, size) covers queue overflow or a watcher restart.
- **Mooring's own deploys are not drift**: the watcher stands down while a
  deployment holds its lock; afterwards live = deployed.
- On a change, the deploy-time check in three stages: SHA-256 vs the last
  deployment → semantic parse and compare → record **drift** (time, inode,
  SHA, masked semantic diff), or "reformatted, no drift".
- **Live file does not parse** is its own finding (dhcpd would fail at its
  next restart; Dan's silent-failure rule).
- GUI: the draft bar turns red within seconds ("dhcpd.conf changed on ns10
  at hh:mm, not by Mooring") with a link to the diff. Deploy stays refused
  (unchanged); reconcile one click away.

### 6.1 What drift means for staging — Dan's decision: A2

Dan framed two readings:
- A1: stop and resolve any drift before staging/testing continues, whether
  or not it touches what is staged.
- **A2 (chosen)**: staging and drift mechanism determine automatically
  whether the domain of the staging and the domain of the drift overlap.
  Overlap (e.g. the drift changed the reservation pool his staged IP changes
  depend on) → stop. No overlap (drift in another pool or in global
  options) → staging and testing continue; the drift is handled after.

Defining "overlap" (Claude's proposal): an entity intersection is not
enough — drift in a *different* entity can endanger the batch (a new pool
overlapping a staged range, a new reservation inside a staged pool range, a
changed inherited global option). So overlap is decided by a **trial
merge**, at stage and at test while a drift is recorded:
1. Import the drifted live file into a scratch copy (reconcile's import).
2. Apply the batch on top.
3. Overlap is either **direct** (a step sets a field the drift also changed
   — the step would silently overwrite the hand edit, even if checks pass)
   or **semantic** (L3 + profile checks fail on the merged result but pass
   on the batch alone).
4. Neither → continue, with a banner "drift elsewhere: …; reconcile before
   deploying".

Deploy stays the hard stop until reconcile; reconcile uses the same merge,
so what staging reported is what reconcile does. Deterministic, all
backend.

### 6.2 On overlap: stop the whole batch — Dan's decision

The batch is the transaction for a set of changes; an overlap stops **the
whole batch**, with the overlapping steps marked to show why.

## 7. Stage is a backend call — Dan confirmed the split (2026-12-05)

- **At Stage** (backend): the step's own values (valid IPv4, low ≤ high,
  inside the subnet, not network/broadcast) plus the drift trial merge
  while a drift is recorded. The browser sends the new step **with the batch
  queued so far** (the trial merge needs the whole batch); refused → error
  on the row, nothing queued; accepted → queued, with a "drift elsewhere"
  warning when one exists. The browser decides nothing.
- **At batch test** (backend): the whole set — C3 overlap, all other L3 and
  profile checks, the drift trial merge again.

## 8. Order — Dan's decision

Two legs, one design:
1. **Drift watcher + drift-aware batch** (built first): folder watch,
   automatic drift check, red banner, trial merge at stage and test,
   whole-batch stop.
2. **Ranges panel**: one panel per subnet, Stage per row, the backend step
   check.

## 9. Leg 1 build decisions (2026-12-05)

- **R2 — Dan**: every change is a stored operation; replay draft + batch onto live (see design doc §6).
- **Shared watcher code — Dan**: the inotify core moves out of
  `internal/leasewatch` into a shared package (`filewatch`: folder watch,
  inode-replace aware, re-arm on `IN_Q_OVERFLOW`/`IN_IGNORED`, debounce,
  safety poll) behind a handler interface (`Changed`, `Rearmed`). Two
  handlers: leases (push snapshot) and conf (drift check). Extraction is the
  leg's first task; leasewatch's existing tests pass unchanged before the
  drift handler is added.
- **Placement — Dan**: the `dhcpd.conf` watcher runs in `mooring-api`; the
  leases watcher **stays in `mooring-leases`** (leg 9b reasons: read-only
  mount, crash isolation, future DHCP home). The shared code is a library
  compiled into both.
- **Safety poll stays on — Dan**, configurable by environment: one variable
  enables it, one sets its period (1–2 minutes). Names and bounds:
  Claude's call (proposal: `MOORING_DRIFT_SAFETY_POLL` on/off, default on;
  `MOORING_DRIFT_SAFETY_POLL_S`, default 60, accepted 60–120).
- **GUI signal — Dan**: Server-Sent Events, `GET /v1/events`, session
  cookie. The **backend classifies** (drift / reformatted / unparseable);
  the GUI only displays. On (re)connect the GUI reads the current drift
  state once (one read per connection, not a poll).
- Mooring's own deploy is not drift: the handler stands down while a
  deployment runs.

### 9.1 Finding: reconcile does not rebase today

Architecture §9.4 says reconcile rebases the draft; the code refuses
reconcile on a non-empty draft (409 `draft_not_empty`,
`internal/api/reconcile.go`). Draft revisions store no request bodies
(`draft.ChangeDesc`: method, path, summary), so applied draft changes cannot
be replayed. Consequence: with drift and changes already applied to the
draft (not just queued in the batch), the only way out today is to discard
the draft. Open for Dan: how the trial merge / reconcile treats changes
already applied to the draft.

## 10. Next (superseded)

Settle §9.1, then the design doc for Dan's approval.
