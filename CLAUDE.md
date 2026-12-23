# Mooring

REST API (Go) that manages ns10's ISC-DHCP `dhcpd.conf`, plus a host restart
helper and a laptop client. Successor to `github.com/oraclepython/dhcpres`
(Python), which stays the reference implementation: its rules R1–R28 and its
behaviour (drift checks, atomic file swap, backups, secret masking) carry over
unless the Mooring design says otherwise.

## Binding rules

- **No secrets in git, issues, PRs or output.** The TSIG secret, API tokens,
  databases and live config copies stay in the gitignored `template/`.
- Never deploy to, restart or roll back ns10 without Dan's explicit go.
- All new work on a dedicated topic branch; never commit straight to `main`.
- Documentation-only changes (Markdown under `docs/`, `CLAUDE.md`,
  `.claude/skills/`) go on a `docs/*` branch; open the PR and merge it
  without asking (Dan, 2026-12-11). Any PR touching code, config, tests or
  `deploy/` still needs Dan's explicit "merge".
- Three index pages track the work (Dan, 2026-12-11/12), each with one
  file per item in a folder beside it:
  `docs/backlog.md` + `docs/01.legs-backlog/B-NNN-*.md` = all planned
  work, with an approximate timeline at the top;
  `docs/legs-index.md` + `docs/02.legs-index/` = work in progress now and
  the next two or three items;
  `docs/legs-done.md` + `docs/03.legs-done/` = done, i.e. merged into
  `main` **and** deployed to ns10 (work that never ships to ns10 is done
  when merged). Read an index, then only the item files at hand. Mark a
  point done in the index and its file as soon as it is; at the next
  checkpoint move its file to `03.legs-done/` and refill Next from the
  timeline.
- Tracking records are approved automatically (Dan, 2026-12-12): changes
  confined to those three index pages and the `01.legs-backlog/`,
  `02.legs-index/` and `03.legs-done/` folders need no question and no
  checkpoint. Make them as soon as the state changes (an item done or
  deployed, a new backlog entry, a done item moved, Next refilled) on a
  `docs/*` branch: `scripts/check-tracking.py` must print `ok`, then open
  the PR and merge it. This approves the records only: starting a leg,
  approving a plan, merging code and anything on ns10 still need Dan.
- Push only to `github.com/oraclepython/*`; never create anything on
  `*.ghe.com`. Before any push or `gh` write, check `git remote -v` and
  `gh auth status` (github.com, account oraclepython).
- Remote: `origin` = `https://github.com/oraclepython/mooring.git` (private,
  created 2026-11-19), default branch `main`. HTTPS auth via the repo-local
  `gh auth git-credential` helper. A local, unversioned `.git/hooks/pre-push`
  refuses any other push URL; recreate it on a fresh clone.

## Subagents (Dan, 2026-12-01)

- Every subagent runs on **sonnet**, implementers and reviewers alike; pass
  `model: sonnet` explicitly. Never switch to opus yourself. If sonnet falls
  short twice on a task, stop and tell Dan.
- Briefs are written so sonnet can succeed, and the controller verifies
  every task itself: skill `mooring-brief`.
- At the end of each leg, report dispatches by model and review-fix rounds
  per task (skill `mooring-checkpoint` §6).

## Workflow skills and tools

- `scripts/gate.sh`: the gate (gofmt, vet, staticcheck, test, static build,
  pinned-dhcpd run when `internal/conf` changed). Prints `gate: green`.
- `mooring-checkpoint`: at the end of each leg, when Dan says "checkpoint",
  or before a break — leg notes, backlog, decisions index, commit, push,
  end-of-leg report.
- `mooring-deploy`: anything on ns10 — the right `deploy/README.md`
  section, behind Dan's go.

## Fresh sessions

- Read this file, then **`docs/legs-index.md` first** (what is in
  progress and what starts next; it links the rest) and the files of the
  items you work on, then
  `docs/design/2026-11-19-mooring-design.md`,
  `docs/design/decisions-index.md`, `docs/backlog.md` (the index: its timeline
  and tables; open `docs/01.legs-backlog/` files only for the items at
  hand), for front-end work
  `docs/design/2026-12-03-frontend-design.md`, and the current leg's
  notes and plan (`docs/design/leg-NN-*.md`, `docs/plans/leg-NN-*.md`) —
  nothing else unless the task needs it.
- `.superpowers/sdd/` is scratch only (gitignored ledgers, briefs, review
  diffs). Anything worth keeping goes into `docs/`.
