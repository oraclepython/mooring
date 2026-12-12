---
name: mooring-checkpoint
description: Use at the end of each Mooring leg, when Dan says "checkpoint", or before a break or /clear — updates the leg notes, docs/backlog.md, docs/design/decisions-index.md and the legs index / legs-done pages (index pages plus one file per item), commits and pushes them, and gives the end-of-leg report.
---

# Mooring checkpoint

A checkpoint makes the repo the memory: a fresh session must be able to
resume from the files alone. Do every step; skip none silently.

## 1. Gather (cheap)

- Current leg: the branch name (`leg/NN-*`) → `docs/design/leg-NN-*.md` and
  `docs/plans/leg-NN-*.md`.
- The SDD ledger, if any: `.superpowers/sdd/leg-NN-*/progress.md` (scratch,
  gitignored). Its `Task N: complete`, `Ruling:`, `minor (deferred)` and
  `Dispatch tally` lines are the inputs for steps 2–4.
- `git log --oneline main..HEAD` for commit hashes.

## 2. Leg notes (`docs/design/leg-NN-*.md`)

Section layout is fixed: 1 Scope, 2 Decisions, 3 Endpoints, 4 Progress or
Dan's answers, 5 Results, 6 Notes for later legs, 7 Decision log.

- **Mid-leg checkpoint:** rewrite §4 "Progress (checkpoint YYYY-MM-DD)": a
  task table (`| Task | State |`, with commit hashes and review state),
  pending rulings still to implement, and minors routed to later tasks.
  Enough to resume without the ledger.
- **End of leg:** fill §5 Results (what was built, per task, with commits;
  what was skipped and why) and §6 Notes for later legs (carries, open
  minors, anything a later leg must know). Replace §4 progress with a short
  pointer or drop it.
- **Decision log (§7):** append one numbered entry per new ruling or Dan
  answer: `N. <where>, YYYY-MM-DD, <who>: <decision and why>`. Correct
  entries a later finding made stale (say so; do not delete history).

## 3. `docs/design/decisions-index.md`

One table row per decision, in the leg's section:
`| <leg>-<id> | <decision, one line> | Dan / Claude's call / Claude → Dan | [leg-NN §7](leg-NN-*.md#7-decision-log) |`.
IDs reuse the leg's own IDs (`7b-§4.5`, `6a-R17`). Fix rows made stale.
Update the "Swept YYYY-MM-DD" line in the header.

## 4. `docs/backlog.md` + `docs/01.legs-backlog/`

One file per entry: `docs/01.legs-backlog/B-NNN-<slug>.md` (next free
number; slug = the title in a few lower-case words) with the lines
`- **Status:**`, `- **Area:**`, `- **Timeline group:**`, `- **Source:**`,
then the context. Plus a row `| [B-NNN](01.legs-backlog/<file>) | Title |
Status |` in the right area table of `docs/backlog.md`, and the ID in a
group of the **Timeline** there (or a new group). Statuses: open, parked,
promoted to leg-NN, done in leg-NN, dropped; change them in the file
**and** the row. Add each deferred minor and parked finding; move
promoted items to "done in leg-NN" when finished. Re-estimate the
timeline's approximate dates; keep the dates Dan pinned. Update "Last
swept".

## 4b. `docs/legs-index.md` → `docs/legs-done.md`

Dan's rules (2026-12-11/12): the backlog holds all planned work with its
timeline; the index holds what is in progress (Now) and what starts next
(Next, two or three items); `legs-done.md` holds what is merged into
`main` and deployed to ns10 (never-shipping work: merged). Each page is an
index; each item is a file in `02.legs-index/` or `03.legs-done/`.

- Mark each point achieved since the last checkpoint `✅ done YYYY-MM-DD
  (PR #N)` in its row and its file's `State:`; strike finished backlog
  items in partly done candidates (`~~B-NNN~~`).
- Move every fully done point to `legs-done.md`: a finished leg becomes
  `03.legs-done/leg-NN-<slug>.md` (delivered, notes · plan links, PR,
  version on ns10) with a row under "Legs"; anything else
  `03.legs-done/item-<date>-<slug>.md` with a row under "Other finished
  items". `git mv` its `02.legs-index/` file there (rewrite it) and delete
  its row from the index.
- Merged but not yet deployed stays under Now. Refill Next from the head
  of the backlog timeline (a new `02.legs-index/N<n>-<slug>.md` per
  item; Dan picks; nothing starts without an approved plan). Update "Last
  swept" on all three pages.
- Run `scripts/check-tracking.py` (also the gate's first step): it must
  print `check-tracking: ok`. It lists every file whose status, title,
  area, timeline group or done mark differs from its index row, and every
  row or file without its partner.

## 5. Commit and push

1. `git remote -v` shows `origin https://github.com/oraclepython/mooring.git`
   and `gh auth status` shows github.com, account `oraclepython`. Anything
   else: stop and tell Dan. Never push to `*.ghe.com`.
2. Confirm `.git/hooks/pre-push` exists (local, unversioned guard); if not,
   recreate it per CLAUDE.md before pushing.
3. On the leg branch (never `main`): stage explicit paths only (the docs
   above, including both legs pages, plus any skill/CLAUDE.md edits made this session), never
   `template/` or `.superpowers/`. Commit
   `leg NN: checkpoint (<one-line summary>)` with the attribution trailer.
4. `git push origin <branch>`, plus any other local branches with
   unpushed commits (push-on-break rule). On a leg or fix branch: no PR,
   no merge. On a docs-only `docs/*` branch: open the PR and merge it
   without asking (Dan, 2026-12-11), then update local `main`. Tracking
   records (the three index pages and their `01`–`03` folders) are
   approved automatically (Dan, 2026-12-12): between checkpoints, keep
   them current the same way, with `scripts/check-tracking.py` ok before
   the merge.

## 6. Report to Dan

- What was recorded, the commit hash, "safe to /clear".
- **End of leg only:** dispatches by model (from the ledger tally, e.g.
  `sonnet 12, opus 0`) and review-fix rounds per task (e.g. `T3: 1, T6b: 1,
  others: 0`), plus any task where sonnet fell short.
- Open questions that need Dan, one line each.
