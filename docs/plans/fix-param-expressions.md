# Fix: `= expression` on Server Parameters — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Steps use checkbox (`- [ ]`) syntax. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Mooring accepts, models, renders and checks `parameter = <data-expression>;` exactly where dhcpd 4.4.3-P1 does.

**Architecture:** The change runs through the catalogue grammar, `model.Param`, import, render and equiv, and then semantic, which treats an expression value as unknown. The API needs no change.

**Spec:** [docs/design/fix-param-expressions.md](../design/fix-param-expressions.md) (binding).

## Global Constraints

- Branch `fix/param-expressions`. Never commit to `main`. Do not push.
- Never read `template/`.
- Every rule cites ISC-DHCP 4.4.3-P1 `file:line`. ISC source: `/tmp/claude-1000/-home-daniel-workspace-mooring/e4300635-2046-4400-b860-740873a29a7b/scratchpad/isc-src/dhcp-4.4.3-P1`.
- dhcpd image `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`; pass `DOCKER_CONTEXT=default` on each command.
- `model_version` stays unchanged. Old revision JSON decodes as before.
- Gate: `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./...`.
- Each commit message ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths.

## Review Focus

1. The set of parameters that accept `=`: no false accept (a dedicated-token keyword) and no false refusal (a server-universe parameter). Task 1's corpus settles both against `dhcpd -t`.
2. Round trip: import → render → import, with an empty semantic diff and SelfCheck passing, for an expression parameter in every scope where the parameter is allowed. Task 2.
3. No semantic check raises an Error from a computed value, and each check that cannot decide raises `S-computed-param`. Task 3.
4. ns10 and `features.conf` are unchanged: import, findings, render bytes and the corpus verdicts are identical to `main`. Every task.

---

### Task 1: Catalogue and corpus

- From `server/stables.c` (server option table) and `server/confpars.c` `parse_statement` (dedicated token cases), derive the Parameter keywords parsed by `parse_option_statement`. Add `Expr bool` (or equivalent) to the catalogue entry, with a cite per group. The argument grammar accepts `= <data-expression>` for these keywords, using the leg-4 expression grammar in data context.
- Corpus family `pexpr:<keyword>`: one accept fixture per listed keyword, plus reject fixtures for keywords that are not on the list (for example `hardware = …` and `fixed-address = …`) and for a numeric expression where a data expression is required, if dhcpd refuses it. Regenerate the golden file with `MOORING_DHCPD=1 … -update`. Every verdict must agree with dhcpd.
- Commit: "catalogue: '= expression' on server parameters (fix)".

### Task 2: Model, import, render, equiv

- `model.Param.Expr expr.Node`. Exactly one of `Args` and `Expr` is set. `Validate` enforces it.
- JSON: an optional `expr` key. A revision without it decodes unchanged. Test: a JSON document saved by `main` decodes, round-trips, and its re-encoded bytes are unchanged.
- Import builds `Expr`. Render uses `expr.Format`. equiv compares `Expr` with `expr.Equal` and treats `Args` versus `Expr` as a change.
- Tests:
  - the probe file from the spec (§1) imports;
  - the round trip and SelfCheck pass for an expression parameter in global, subnet, host and class scope;
  - ns10 render bytes are unchanged.
- Commit: "model, render, equiv: parameter expressions (fix)".

### Task 3: Semantics and API check

- `semantic.Effective`: a parameter set by an expression is reported as Conditional, with the expression's canonical text as its value.
- List every check that reads a parameter's value (grep `internal/conf/semantic`). For each, treat an expression as unknown: no Error from it. Emit a Warning `S-computed-param` with a stable ID per (check, path) whose message names the check. Write a test for each check.
- API: `POST /v1/global/statements {"statement": "ddns-hostname = concat(\"h-\", …)"}` gives 200, and the round trip through GET works.
- Close-out:
  - run the full gate;
  - correct the leg 6a notes §7 line about duplicate hardware: import already refuses it, in agreement with dhcpd;
  - update `docs/design/fix-param-expressions.md` with §3 Results and Status "built, awaiting Dan's review".
- Commit: "semantic, api: computed parameter values; notes (fix)". Stop.
