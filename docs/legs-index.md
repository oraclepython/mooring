# Legs index

**Work being done now, or starting in the very near future.** A fresh
session reads this page first; everything else is reached from here.

## The three pages (Dan, 2026-12-12)

| Page | Holds | Order |
| --- | --- | --- |
| [`backlog.md`](backlog.md) | All planned work and todo, with an **approximate timeline** | Timeline at the top (groups in the order they are planned, with rough dates); below it, entries by area, numbered in the order they were raised |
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
  leg. Decisions are in [`design/decisions-index.md`](design/decisions-index.md).
- New work worth doing goes into the backlog **and** into a timeline group,
  never only into an area table.

## Keeping this page current (Dan's rule, 2026-12-11)

- **As soon as a point is achieved** (merged, and deployed if it ships to
  ns10), mark it in place, in its row here and in its file
  (`State:`): `✅ done YYYY-MM-DD (PR #N)`. Inside a file, strike out each
  finished backlog item: `~~B-146~~`.
- **At the next checkpoint**, move every fully done point to
  [`legs-done.md`](legs-done.md) (its file moves from `02.legs-index/` to
  `03.legs-done/`) and delete its row here; a partly done item
  stays with its finished items struck out. Refill Next from the backlog
  timeline and re-estimate the timeline's dates.

Last swept 2026-12-17: main accdc01, code eef73d1, the same code as on ns10.

**Each item is its own file** in [`02.legs-index/`](02.legs-index/)
(`N<n>-<slug>.md` for candidates and legs, `HK-…` for housekeeping). This
page is the index: read it, then open only the files of the items at hand.
Likewise [`01.legs-backlog/`](01.legs-backlog/) and
[`03.legs-done/`](03.legs-done/) hold one file per backlog entry and per
finished item.

## Now

| # | Item |
| --- | --- |
| [N11](02.legs-index/N11-ui-redesign.md) | UI redesign, leg 17: 17a Foundation ✅ done 2026-12-12 (PR #74); 17b entity pages ✅ done 2026-12-12 (PR #78, on ns10 at 4bbb93d); 17b2 DHCP config entity pages ✅ done 2026-12-12 (PR #80, on ns10 at 22c41d6); 17c1 Settings › DHCP server ✅ done 2026-12-13 (PR #82, on ns10 at bd3778d); 17c2 Mooring options ✅ done 2026-12-17 (PR #85, on ns10 at 526ca63); 17d operations and monitoring ✅ done 2026-12-18 (PR #94, on ns10 at 6bbd09a); 17e export and clean-up ✅ done 2026-12-18 (PR #98, on ns10 at 4f6769c) |
| [N4](02.legs-index/N4-lifecycle-and-dns-follow-ups.md) | Lifecycle and DNS follow-ups: 18a deletion safety ✅ done 2026-12-17 (PR #90, on ns10 at eef73d1); 18b minors ✅ done 2026-12-18 (PR #100, on ns10 at fa39812) |

## Next (not approved; Dan chooses)

| # | Item |
| --- | --- |
| [N1](02.legs-index/N1-event-pipeline-reliability.md) | Event pipeline reliability |
| [N5](02.legs-index/N5-event-and-history-edges.md) | Event and history edges |

## Housekeeping, not legs

| # | Item |
| --- | --- |
| [HK B-053](02.legs-index/HK-B-053-remove-test-host.md) | remove the test host `mooring-test-imaginary` from ns10 |
| [HK B-102](02.legs-index/HK-B-102-brief-template-habits.md) | co-author trailer and test-first order in the `mooring-brief` template |
| [HK](02.legs-index/HK-old-agent-worktrees.md) | delete the 3 old agent worktrees |

## How a leg runs

Pick from Next → leg notes `docs/design/leg-NN-*.md` and plan
`docs/plans/leg-NN-*.md` (skill `mooring-brief`) → Dan approves the plan →
it moves to **Now** → topic branch, sonnet subagents, `scripts/gate.sh`
green → PR → Dan says go for the merge → deploy with skill
`mooring-deploy` behind Dan's go → mark it done here →
`mooring-checkpoint` moves it to `legs-done.md`.
