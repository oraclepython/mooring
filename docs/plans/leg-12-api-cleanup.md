# Leg 12: API cleanup — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Briefs in `.superpowers/sdd/leg-12/task-N-brief.md` are the binding requirements.

**Goal:** close the parked API minors Dan chose (see `docs/design/leg-12-api-cleanup.md` §1–§2).

**Spec:** `docs/design/leg-12-api-cleanup.md` (binding).

## Global Constraints

- Branch `leg/12-api-cleanup`; never commit to `main`; do not push (controller pushes at breaks).
- ns10 never touched; never read `template/`; no secrets in output.
- ns10-anon render bytes and goldens unchanged.
- TDD with a behavioural RED. Gate: `scripts/gate.sh` prints `gate: green`.
- Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`; stage explicit paths.

## Tasks

### Task 1: API fixes and coverage (`internal/api`)
B-003 malformed subnet key → 400 `invalid_key`; B-006 custom option on a pool test; B-002 verification tests; B-005 invariant comment. **Commit** `api: malformed subnet keys are 400, custom option coverage (leg 12)`.

### Task 2: Self-check order (`internal/draft`, `internal/conf/render`)
B-012: `render.CompareStructure`, pipeline order structure → comments → full compare. **Commit** `draft: structural self-check before the comment check (leg 12)`.

### Task 3: Conf housekeeping (`internal/conf`)
B-011 shared comment helpers; B-067 sem corpus pins Warnings. **Commit** `conf: shared comment helpers, sem corpus pins warnings (leg 12)`.

### Task 4: Docs (controller)
OpenAPI: B-008 enum, B-009 round-trip note, B-003 `invalid_key`; architecture §11/§13 leg 11 done (B-057); backlog (B-002, B-003, B-005, B-006, B-008, B-010, B-011, B-012, B-036, B-057, B-065, B-067); leg notes §3.
