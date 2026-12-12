# Legs index

**Work being done now, or starting in the very near future.** A fresh
session reads this page first; everything else is reached from here.

## The three pages (Dan, 2026-12-12)

| Page | Holds | Order |
| --- | --- | --- |
| [`../backlog.md`](../backlog.md) | All planned work and todo, with an **approximate timeline** | Timeline at the top (groups in the order they are planned, with rough dates); below it, entries by area, numbered in the order they were raised |
| **This page** | What is in progress (**Now**) and what starts next (**Next**, two or three items) | The order work will start |
| [`legs-done.md`](legs-done.md) | Work that is **done**: merged into `main` **and** deployed to ns10 | Newest at the bottom |

Work moves in one direction: backlog timeline → Next → Now → done.

- **Picking work.** Dan picks from Next; Next is refilled from the head of
  the backlog timeline. Nothing starts without leg notes, a plan and Dan's
  approval ([how a leg runs](#how-a-leg-runs)).
- **Done** means merged into `main` and running on ns10. Work that never
  ships to ns10 (docs, skills, process, laptop tooling) is done when merged.
  Merged but not yet deployed is still **Now**.
- **Details** live in one place: the backlog entry (`B-NNN`) for an item,
  the leg notes and plan (`docs/design/leg-NN-*.md`, `docs/plans/…`) for a
  leg. Decisions are in [`decisions-index.md`](decisions-index.md).
- New work worth doing goes into the backlog **and** into a timeline group,
  never only into an area table.

## Keeping this page current (Dan's rule, 2026-12-11)

- **As soon as a point is achieved** (merged, and deployed if it ships to
  ns10), mark it in place: `✅ done YYYY-MM-DD (PR #N)`. Inside a row,
  strike out each finished backlog item: `~~B-146~~`.
- **At the next checkpoint**, move every fully done point to
  [`legs-done.md`](legs-done.md) and delete it here; a partly done item
  stays with its finished items struck out. Refill Next from the backlog
  timeline and re-estimate the timeline's dates.

Last swept 2026-12-12: main 8de7978, code 09f9e43, the same code as on ns10.

## Now

Nothing in progress. Legs 16a and 16b were finished on 2026-12-12 (below).

## Next (not approved; Dan chooses)

| # | Candidate | Backlog | Why / size |
| --- | --- | --- | --- |
| N1 | **Event pipeline reliability** | B-139, B-137, B-135, B-140/B-154, B-141 | B-139 can skip events with no gap reported (breaks the silent-failure rule): add a spool epoch to the events protocol and cursor. Self-healing spool/cursor, helper health beyond sockets, fix the load-dependent flaky tests (gates currently run one at a time). Medium: plan and build in a day, deploy the next. |
| N4 | **Lifecycle and DNS follow-ups** | B-162, B-159, B-160, B-161, B-153, B-157 | A settings save with no changes still logs as a change (seen on ns10); outage table growth; 15d/15e residuals and minors. **Must land before the first automatic deletion, about 2026-12-27.** Medium. |

## Done, waiting for the checkpoint

| # | Item | Backlog |
| --- | --- | --- |
| N2 | **Retire the pair-era ns10 checks** ✅ done 2026-12-12 (PR #63, leg 16a, on ns10 d5ea554) | ~~B-103~~, ~~B-073~~ |
| N3 | **No status polling in `mooring-leases`** ✅ done 2026-12-12 (PR #65, leg 16b, on ns10 09f9e43) | ~~B-111~~ |

## Housekeeping, not legs

- B-053: remove the test host `mooring-test-imaginary` from ns10 (needs Dan's go).
- B-057: write a short leg-11 (cut-over) note recording that it is done.
- B-102: put the co-author trailer and test-first order into the `mooring-brief` template.
- Delete the 3 old agent worktrees under `.claude/worktrees/` (detached HEADs).

## How a leg runs

Pick from Next → leg notes `docs/design/leg-NN-*.md` and plan
`docs/plans/leg-NN-*.md` (skill `mooring-brief`) → Dan approves the plan →
it moves to **Now** → topic branch, sonnet subagents, `scripts/gate.sh`
green → PR → Dan says go for the merge → deploy with skill
`mooring-deploy` behind Dan's go → mark it done here →
`mooring-checkpoint` moves it to `legs-done.md`.
