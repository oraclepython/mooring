# Leg 16a: Retire the pair-era ns10 checks — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Goal:** the ns10 profile no longer reports `ns10-pair`,
`ns10-twin-alone` or `ns10-dns`. Notes: `docs/design/leg-16a-retire-pair-checks.md`.

**Branch:** `leg/16a-retire-pair-checks` from main f66ac39.

## Task 1 — remove the checks (`internal/profile/ns10`, one API test)

One sonnet implementer, brief
`.superpowers/sdd/leg-16a/task-1-brief.md`. Test first: change the tests
to expect no pair/twin/DNS finding, watch them fail, then remove the code.

- [x] `internal/profile/ns10/checks.go`
  - Delete the `// Pairs.` and `// DNS.` blocks of `Check`, about lines
    446–513.
  - Delete `byName`, about lines 389–394.
  - Delete the IDs `CheckPair`, `CheckTwinOnly` and `CheckDNS`, and
    `msgPair`, `srcPair` and `srcDNS`.
  - Delete the helpers and constants that are now unused: `AdGuard`,
    `Technitium`, `ClientVLANs`, `AdsSuffix`, `ownOption`, `hasHardware`,
    `exactly`, `u32`, `firstAddr`. Keep anything the compiler or
    staticcheck shows is still used.
- [x] `internal/profile/ns10/checks_test.go` `TestNS10Checks`
  - Every `pair *`, `twin alone` and `dns *` case expects `nil`.
  - Drop their `wantMsg` entries, the `case "ns10-pair", …` severity arm
    and the `ns10-twin-alone` exemption.
- [x] `internal/profile/ns10/acceptance_test.go`
  - Drop the five pair/twin/DNS counts from `want` and the
    `ns10-twin-alone` key special case.
  - Delete the pair-count block after `semantic.Places`, together with
    imports that become unused.
- [x] `internal/profile/ns10/local_test.go`: drop the `ns10-twin-alone`
  key special case.
- [x] `internal/api/profile_ns10_test.go`: rename `TestNS10PairWarnings` to
  `TestNS10NoPairWarnings`. It makes the same two writes, each expecting
  200 and no warning whose check is `ns10-pair`, `ns10-twin-alone` or
  `ns10-dns` (use `hasWarning`).
- [x] `.claude/skills/mooring-api/SKILL.md` line 61: give `ns10-C2` as the
  example instead of `ns10-dns`.
- [x] `scripts/gate.sh` prints `gate: green`. One commit:
  `ns10: retire the pair-era checks (leg 16a)`.

## Controller

- [x] Gate green. Run `grep -rn "ns10-pair\|twin-alone\|ns10-dns" internal cmd .claude`: it
  finds nothing but the regression tests. Scan the diff.
- [x] Mark B-103 and B-073 done in `docs/backlog.md`. PR; ask Dan "merge PR #N?".
- [x] Deploy behind Dan's go (`mooring-deploy`). Then
  `POST /v1/draft/validate` must answer `ok: true` with none of the three checks.
- [x] `legs-index.md`: N2 `✅ done`.
