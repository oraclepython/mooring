# Legs index

The single list of what to work on next. Built work is recorded in
[`legs-done.md`](legs-done.md). Decisions are in
[`decisions-index.md`](decisions-index.md), and the full detail of every
open item is in [`../backlog.md`](../backlog.md).

## Keeping this page current (Dan's rule, 2026-12-11)

- This page is where "what's next" is tracked. New work that is worth doing
  goes here as a candidate or housekeeping point, not only into the backlog.
- **As soon as a point is achieved** (merged, and deployed if it ships to
  ns10), mark it in place: `✅ done YYYY-MM-DD (PR #N)`. Inside a candidate
  row, strike out each finished backlog item: `~~B-146~~`.
- **At the next checkpoint**, move every fully done point to
  [`legs-done.md`](legs-done.md): a finished leg to its "Legs" table (with
  links to its notes and plan), anything else to "Other finished items".
  Then delete it here. A candidate that is only partly done stays, with
  its finished items struck out.
- Re-sweep the candidates at each checkpoint: new open backlog items join a
  candidate or a new one; renumber only if the order changes.

Last swept 2026-12-11: main 7cdcedb, code f9aee6b, the same code as on ns10.

## Next: candidate legs (not approved; Dan chooses)

Ordered by Claude's recommendation. Each one needs leg notes, a plan and
Dan's approval before work starts ([legs need approval](#how-a-leg-runs)).

| # | Candidate | Backlog | Why / size |
| --- | --- | --- | --- |
| N1 | **Event pipeline reliability** | B-139, B-137, B-135, B-140/B-154, B-141 | B-139 can skip events with no gap reported (breaks the silent-failure rule): add a spool epoch to the events protocol and cursor. Self-healing spool/cursor, helper health beyond sockets, fix the load-dependent flaky tests (gates currently run one at a time). Medium. |
| N2 | **Retire the pair-era ns10 checks** ✅ done 2026-12-12 (PR #63, leg 16a, on ns10 d5ea554) | ~~B-103~~, ~~B-073~~ | Dan said yes 2026-12-05. `ns10-pair`, `ns10-twin-alone`, `ns10-dns` cause most of the 25 warnings that come back on every write. Small, its own branch. |
| N3 | **No-polling review of `mooring-leases`** ✅ done 2026-12-12 (PR #65, leg 16b, on ns10 09f9e43) | ~~B-111~~ | Still polls (5 min safety net plus helper status). Move it to events from the 15b generator, keep a configurable poll only as a safety net. Small to medium. |
| N4 | **Lifecycle and DNS follow-ups** | B-162, B-159, B-160, B-161, B-153, B-157 | A settings save with no changes still logs as a change (seen on ns10); outage table growth; 15d/15e residuals and minors. Should land before the first auto-deletion, around 2026-12-27. Medium. |
| N5 | **Event and history edges** | B-142, B-143, B-144, B-145, B-146, B-147, B-148, B-149, B-150, B-151, B-132, B-133, B-134, B-136, B-138 | Leftovers from the 15b–15c reviews. Start with B-146 (MAC filter is case-sensitive), B-150 (history gaps only logged) and B-149 (restore drops comments). Medium, can be split. |
| N6 | **API refactor (structure only)** | B-095, B-106, B-115, B-118, B-119, B-120 | Move about 230 legacy tests off the name→id translation; split `internal/api/blocks.go` (about 1,900 lines); share one `listen()` helper; fix the Stage and batch order issues. No behaviour change apart from the B-118–B-120 fixes. Medium. |
| N7 | **Conf and semantics edges** | B-100, B-126, B-127, B-128, B-129, B-130, B-131, B-123 | Scope chain for shared-network pools, case-only rename, `wrong_kind` codes, a content hash for the dhcpd load check. Small items, can be done together. |
| N8 | **UI polish** | B-107, B-108, B-113, B-122, B-080–B-087, B-094, B-097 | Grid, reserve-from-lease form, the event stream that outlives its session (B-113 is a security item: do it first), CSP, static assets. Small items. |

Housekeeping, not legs:

- B-053: remove the test host `mooring-test-imaginary` from ns10 (needs Dan's go).
- B-057: write a short leg-11 (cut-over) note recording that it is done.
- B-102: put the co-author trailer and test-first order into the `mooring-brief` template.
- Delete the 3 old agent worktrees under `.claude/worktrees/` (detached HEADs).

Parked by Dan (do not start without asking): B-059 `moor` laptop client,
B-039 DHCPv6, B-049 Postgres, B-050 clustering, B-018 named tokens,
B-019 mTLS, B-020 several drafts, B-021 three-way merge, B-063 licence and
public repo, B-064 the name.

## How a leg runs

Pick a candidate → leg notes `docs/design/leg-NN-*.md` and plan
`docs/plans/leg-NN-*.md` (skill `mooring-brief`) → Dan approves the plan →
topic branch, sonnet subagents, `scripts/gate.sh` green → PR → Dan says go
for the merge → deploy with skill `mooring-deploy` behind Dan's go →
`mooring-checkpoint`: mark it done here, then move it to `legs-done.md`.
