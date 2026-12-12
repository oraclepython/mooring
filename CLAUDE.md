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
- `docs/design/legs-index.md` tracks what's next. Once a point is done, mark
  it done there; at the next checkpoint move it to
  `docs/design/legs-done.md` (Dan, 2026-12-11).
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

## Workflow skills and tools

- `scripts/gate.sh`: the gate (gofmt, vet, staticcheck, test, static build,
  pinned-dhcpd run when `internal/conf` changed). Prints `gate: green`.
- `mooring-checkpoint`: at the end of each leg, when Dan says "checkpoint",
  or before a break — leg notes, backlog, decisions index, commit, push,
  end-of-leg report.
- `mooring-deploy`: anything on ns10 — the right `deploy/README.md`
  section, behind Dan's go.

## Fresh sessions

- Read this file, `docs/design/2026-11-19-mooring-design.md`,
  `docs/design/legs-index.md` (what's next),
  `docs/design/decisions-index.md`, `docs/backlog.md`, for front-end work
  `docs/design/2026-12-03-frontend-design.md`, and the current leg's
  notes and plan (`docs/design/leg-NN-*.md`, `docs/plans/leg-NN-*.md`) —
  nothing else unless the task needs it.
- `.superpowers/sdd/` is scratch only (gitignored ledgers, briefs, review
  diffs). Anything worth keeping goes into `docs/`.
