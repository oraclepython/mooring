---
name: mooring-brief
description: Use when writing a Mooring leg plan or a task brief for a subagent, or dispatching one — templates sized so a sonnet-level implementer succeeds, the dispatch prompt, and the ledger/tally lines.
---

# Mooring plans, briefs and dispatches

Binding (CLAUDE.md): every subagent runs on **sonnet**, `model: sonnet`
set explicitly. If sonnet falls short twice on one task, stop and tell Dan;
never switch to opus.

## Sizing rule

A brief is ready only if a sonnet implementer needs no design judgment:
exact files (with line anchors from `grep -n`), exact interfaces, exact
error codes/paths/messages, test cases written out, gate, commit message.
If writing that requires a design choice: make it as a ledger `Ruling:` when
it is Claude's call, or settle it with Dan first when it is his. Too big or
too vague → split (6a/6b/…) so each part touches one package area.

Gather anchors cheaply: `grep -n '^func X'` and read ±30 lines, never whole
files. A plan task line like "Close-out: batches, docs" is NOT a brief.

## Task brief template (`.superpowers/sdd/<plan>/task-N-brief.md`)

```markdown
# Task N — <title> (<package area>)

Leg NN, part i of k. Branch `leg/NN-…`, in place. Base: <hash>. Runs after <task>.
<One sentence: why this exists / which rule (e.g. Dan's silent-failure rule).>

## Pattern to copy
<existing function/test/fixture to imitate, file:line>

## 1. <item>
- What: <behaviour, exact values: status, code, path, message>
- Where: <file:line, function names>
- Test first: <test name, file, input, expected>; watch it fail.
- Edge cases: <listed>

## Done when
`scripts/gate.sh` prints `gate: green`. One commit: `<area>: <summary> (leg NN)`.
```

Keep rulings binding and verbatim in the brief, not in the dispatch.

A task that changes `internal/api/openapi.json` runs `npm run gen:api` in
`web/` and commits `schema.d.ts` with it.

## Dispatch prompt (Agent tool, `model: sonnet`, general-purpose)

1. One line: where the task fits (leg, area).
2. "Read this first — it is your requirements, with the exact values to use
   verbatim: <brief path>". Never "read the plan".
3. Facts from earlier tasks the brief cannot know (probe verdicts, renamed
   functions).
4. Rules: never read `template/`; no secrets in output; never touch ns10,
   push or merge; commit locally, explicit paths, never stage `CLAUDE.md`,
   `.claude/`, `scripts/` unless the task is about them; no subagents;
   test-first; gate is `scripts/gate.sh`; commit trailer
   `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`; economise
   tokens (read only named files/ranges, quiet tests, no re-reads).
5. Report contract: full report to `task-N-report.md` next to the brief;
   return only status (DONE / DONE_WITH_CONCERNS / BLOCKED /
   NEEDS_CONTEXT), commit, one-line test summary, concerns.

Fix rounds: resume the same agent (SendMessage) with the findings, the
covering test to add first, and "append `## Fix round R` to the report".

## Verification (the controller, after every task)

- Mechanical/small: `scripts/gate.sh` green + scan the diff
  (`git diff BASE HEAD -- <non-test paths>`). Look for: new code actually
  wired in (called, registered, routed), tests that exercise the real path
  rather than a helper directly, OpenAPI updated with new codes.
- Security-sensitive or pipeline (helper, deploy, drift, auth/tokens):
  read the full diff carefully; plus the final whole-branch review.
- A sonnet re-review (`model: sonnet`) for larger diffs, given the brief,
  report and `review-package` diff file.

## Ledger lines (`progress.md`)

- `Task N: dispatched (sonnet), BASE <hash>.`
- `Task N: implemented <a>..<b> (<one line>). Controller verify: <result>.`
- `Task N: fix round R/5 (<X> addressed, <Y> open — <one-liners>; commits <a>..<b>). Sonnet shortfall count on N: k of 2.`
- `Task N: complete (commits <a>..<b>, review clean)`
- `Ruling: <decided> — <why> — <cost if wrong>`
- `Task N minor (deferred): <one-liner>` (goes to backlog at checkpoint)
- `Dispatch tally: opus X, sonnet Y` — update on every dispatch; the
  end-of-leg report reads it.
