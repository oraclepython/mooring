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
- Push only to `github.com/oraclepython/*`; never create anything on
  `*.ghe.com`. Before any push or `gh` write, check `git remote -v` and
  `gh auth status` (github.com, account oraclepython).
- Remote: `origin` = `https://github.com/oraclepython/mooring.git` (private,
  created 2026-11-19), default branch `main`. HTTPS auth via the repo-local
  `gh auth git-credential` helper. A local, unversioned `.git/hooks/pre-push`
  refuses any other push URL; recreate it on a fresh clone.

## Checkpoints and fresh sessions

- **Checkpoint:** at the end of each leg, or when Dan says "checkpoint",
  update the current leg's notes (`docs/design/leg-NN-*.md`),
  `docs/backlog.md` and `docs/design/decisions-index.md`, commit and push
  them, then tell Dan it is safe to `/clear`.
- **Fresh session:** read this file,
  `docs/design/2026-11-19-mooring-design.md`,
  `docs/design/decisions-index.md`, `docs/backlog.md`, and the current leg's
  notes and plan (`docs/design/leg-NN-*.md`, `docs/plans/leg-NN-*.md`) —
  nothing else unless the task needs it.
- `.superpowers/sdd/` is scratch only (gitignored ledgers, briefs, review
  diffs). Anything worth keeping goes into `docs/`.
