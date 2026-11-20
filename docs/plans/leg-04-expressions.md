# Leg 4: Expressions, Conditional and Event Blocks — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Mooring parses every dhcp-eval(5) expression into a typed tree and refuses type errors and meaningless uses. It also checks the bodies of `if` / `switch` / `on` / `define`, and the expression-carrying statements, all agreeing with the real `dhcpd -t` 4.4.3-P1.

**Architecture:**
- `internal/conf/expr` is a new package: a typed AST plus a precedence-climbing parser over leg-1 tokens that mirrors `parse_expression` / `parse_non_binary`. It also holds a function catalogue (`functions.go`).
- `internal/conf/catalogue` gains an executable-context flag in the Checker and handlers for expression statements, and stops treating these keywords as Deferred.
- The corpus gains expression, type-error and body-placement fixtures.

**Tech Stack:** Go 1.27 standard library; Docker only for `MOORING_DHCPD=1` tests.

**Spec:** [docs/design/leg-04-expressions.md](../design/leg-04-expressions.md) (binding; read first), plus the leg-3 notes §5 (executable-body context) and the leg-2 notes §5 (checker contract).

## Global Constraints

- Branch `leg/4-expressions`; never commit to `main`; do not push.
- Never read, print or quote anything under `template/`.
- Findings and errors never contain source text or values.
- Every function and operator entry, and every "no meaning" or type rule, cites ISC-DHCP 4.4.3-P1 `file:line`.
- ISC source: `/tmp/claude-1000/-home-daniel-workspace-mooring/e4300635-2046-4400-b860-740873a29a7b/scratchpad/isc-src/dhcp-4.4.3-P1`, or re-download `https://downloads.isc.org/isc/dhcp/4.4.3-P1/dhcp-4.4.3-P1.tar.gz` (sha256 `0ac416bb55997ca8632174fd10737fd61cdb8dba2752160a335775bc21dc73c7`). Never commit ISC source.
- dhcpd image `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`. Docker only with `DOCKER_CONTEXT=default` set per command.
- The leg-2/3 public API stays compatible:
  - `Check(f)`, `NewChecker`, `Checker.Check`, `Finding`, the `CheckID` constants and `Registry()` keep their signatures;
  - `CheckStatement` gains its executable-context parameter **once** in Task 4; update its callers and tests.
- The agreement rules are unchanged. A dhcpd reject must be refused. A dhcpd accept may be refused only for NoEffect, Unsupported, registry policy, or the new `L4-no-meaning`. `L4-no-meaning` must cite the source line that proves the function cannot yield a value there.
- Every exported identifier has a doc comment. Gate: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./...` on any task that touches the corpus.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths only.

## Review Focus

1. Precedence and associativity: `a = b and c or d`, `not a and b`, `1 + 2 * 3`. They must parse exactly as dhcpd's `op_precedence` table does (`common/parse.c`). Task 1, `TestPrecedence`.
2. Type errors dhcpd rejects: a data expression in `if`, a boolean in `option x = …`, `substring` with a data length. They must be `L4-type`, and the corpus must agree. Task 2, Task 6.
3. Declarations inside an `if` or `on` body are refused (probed reject); options and parameters inside them are accepted. Task 4, `TestExecutableBodies`.
4. `case "a": option domain-name "x";` is split correctly. A case value whose type differs from the switch's is refused. Task 5, `TestSwitchCase`.
5. ns10 (no expressions) still gives exactly 34 `L2-unknown`, and `features.conf` still gives no findings. Every task's test run.

---

### Task 1: Expression AST and parser

**Files:**
- Create: `internal/conf/expr/ast.go`, `internal/conf/expr/parser.go`
- Test: `internal/conf/expr/parser_test.go`, `internal/conf/expr/fuzz_test.go`

**Interfaces:**
- Produces:
  - `type Type uint8` with `Boolean, Data, Numeric, Any`, and `String()`.
  - `type Node interface{ Pos() pos.Pos; Type() Type }`.
  - Concrete nodes: `*Call{Name string; Args []Node}`, `*Binary{Op string; L, R Node}`, `*Not{X Node}`, `*Literal{Kind; Text-free value fields}`, `*OptionRef{Space, Name string}`, `*VarRef{Name string}`, `*Paren`. Nodes keep positions. A literal keeps typed values (string bytes, number, IP), never the raw source text in any error.
  - `func Parse(toks []lexer.Token, want Type) (Node, []lexer.Token, error)` parses one expression from significant tokens (trivia already dropped) and returns the remaining tokens. `want` is the context type: Boolean for `if`, Data for `option x =`, Numeric, or Any. Errors are `*pos.Error` with fixed messages.
  - The parser mirrors `parse_expression` (:4463) and `parse_non_binary` (:3554). Precedence follows `op_precedence`, cited. Binary operators are `=`, `!=`, `~=`, `~~`, `and`, `or`, `+`, `-`, `*`, `/`, `%`, `&`, `|`, `^`.
  - `+`, `*`, `/`, `%`, `&`, `|`, `^` are Word tokens today. Because the lexer keeps them inside words, splitting a Word like `1+2` is the parser's job. Document how, and test `1+2` and `1 + 2`.

- [ ] **Step 1: Failing tests.**
  - `TestPrecedence` covers the Review Focus 1 cases. Assert the tree shape via a test-only `String()` that prints the s-expression.
  - `TestParseForms` covers one example per non-binary form: `substring(option host-name, 0, 3)`, `concat("a", "b")`, `exists user-class`, `known`, `static`, `option routers`, `config-option domain-name`, `packet(0, 1)`, `hardware`, `leased-address`, `encode-int(1, 8)`, `extract-int(option x, 16)`, `binary-to-ascii(10, 8, ".", leased-address)`, `pick-first-value(option a, "x")`, `lcase(…)`, `ucase(…)`, `reverse(1, …)`, `suffix(…, 2)`, `encapsulate foo`, `gethostname()`, `filename`, `server-name`, `lease-time`, `client-state`, `host-decl-name`, `null`, `colon hex 01:02`, a string, a number, a variable reference, `variable-exists x`.
  - Error cases with positions.
  - `FuzzParse`: never panics, and any error has an offset within the input.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "expr: typed AST and parser (leg 4)".

---

### Task 2: Function catalogue and type checking

**Files:**
- Create: `internal/conf/expr/functions.go`, `internal/conf/expr/types.go`
- Test: `internal/conf/expr/types_test.go`

**Interfaces:**
- Produces:
  - `type Func struct{ Name string; Args []Type; Variadic bool; Result Type; Meaning, Source string; Unsupported string; NeedsContext Context }`.
  - `type Context uint16` with flags `LeaseEvent` (inside `on commit|release|expiry`), `Packet` (evaluating against a client packet), `Host`, …, defined by what the source shows.
  - `func Lookup(name string) (*Func, bool)`.
  - `func Check(n Node, want Type, ctx Context, reg OptionResolver) []Problem`, where `type Problem struct{ Pos pos.Pos; Kind ProblemKind }` and the kinds are `TypeMismatch`, `NoMeaning`, `UnknownFunction`, `UnknownOption`, `Unsupported`.
  - `type OptionResolver interface{ Option(space, name string) (*catalogue-free view…) }`. Keep `expr` independent of `catalogue`: define a tiny interface here with just what `expr` needs (whether the option exists and its format's data/numeric type). The catalogue's Registry implements it via an adapter in Task 3.
  - DNS-update functions (`ns-update`, `update`, `delete`, `not exists`, …) are Unsupported: "removed from dhcpd 4.4" (probed reject).
  - `execute`: per leg notes §2 question 1 (Dan). Until he rules, mark it Unsupported, with the recommended reason.

- [ ] **Step 1: Research.** For each function and operator, take its argument and result types from `parse_non_binary` and the `is_*_expression` helpers in `common/tree.c`, and cite them. For "no meaning", find where the evaluator (`common/tree.c` `evaluate_*`) can only yield a value under a condition, for example `leased-address` needs a lease. Mark `NeedsContext` only where the source proves the function yields nothing outside that context. Mark anything uncertain with `// UNSURE:` and do not refuse it.
- [ ] **Step 2: Failing tests.**
  - `TestTypes`: `if substring(…)` → TypeMismatch; `option x = exists y` → TypeMismatch; `substring(a, "x", 1)` → TypeMismatch.
  - `TestNoMeaning`: at least one function per context flag, with its cite.
  - `TestEveryOperatorCatalogued`: every `expr_*` the parser can produce maps to a catalogue entry.
- [ ] **Step 3:** FAIL → implement → PASS. Gate. Commit "expr: function catalogue and type checking (leg 4)".

---

### Task 3: Expression statements in the Checker

**Files:**
- Modify: `internal/conf/catalogue/checker.go`, `internal/conf/catalogue/declarations.go` (`set`, `unset`, `eval`, `log`, `return`, `break`, `add`, `define`, `if`, `elsif`, `else`, `switch`, `case`, `default`, `on` stop being Deferred; class `match if` / `match` / `spawn with` and subclass data get expression grammars)
- Create: `internal/conf/catalogue/exprstmt.go`
- Test: `internal/conf/catalogue/exprstmt_test.go`

**Interfaces:**
- Produces:
  - new `CheckID`s `L4-type`, `L4-no-meaning`, `L4-syntax`, `L4-unsupported`, `L4-pairing`;
  - a Registry adapter implementing `expr.OptionResolver`.

  Statement handling:
  - `option NAME = expr` is checked as Data, or Numeric where the option's format is numeric (cite `parse_option_statement` :4903).
  - `set var = expr` is Any.
  - `eval expr`.
  - `log (priority, data)`, where priority is one of `fatal`, `error`, `info`, `debug` (cite).
  - `return expr` only inside `define`.
  - `match if bool`, `match data`, `spawn with data` only in a class.
  - A subclass's data is Data.
  - `if bool`.

- [ ] **Step 1: Failing tests.** `TestExpressionStatements` checks inputs against exact `Finding.String()` lists, covering:
  - every statement form valid;
  - one type error per form;
  - an unknown function → `L4-syntax`;
  - `ns-update` → `L4-unsupported`.

  `TestCheckNS10Fixture` must stay at 34.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: expression statements (leg 4)".

---

### Task 4: Executable-body context

**Files:**
- Modify: `internal/conf/catalogue/checker.go`, `internal/conf/catalogue/check.go`, `internal/conf/catalogue/scope.go`
- Test: `internal/conf/catalogue/exec_test.go`

**Interfaces:**
- Produces:
  - `type Context struct{ Scope Scope; Exec bool; Event bool; InDefine bool }`, or an equivalent that you document.
  - `CheckStatement(words []lexer.Token, block bool, ctx Context) []Finding`. This is the single signature change of this leg; update all callers.
  - Inside an executable body, a statement is allowed only if it is an executable statement (`parse_executable_statement` cases, plus parameters via the `config_universe` fallback, plus options) **and** the enclosing declaration scope allows it.
  - Declarations in a body → `L2-placement`, with Msg "not allowed inside a conditional or event block".
  - `on` inside an `on` body: follow the source.
  - Repeat checks inside bodies are per body instance. Options set in different branches of an `if` are not repeats of each other.

- [ ] **Step 1: Failing tests.** `TestExecutableBodies`:
  - `if exists a { host h { } }` → `L2-placement`;
  - `if exists a { option domain-name "x"; default-lease-time 60; }` → none;
  - `subnet … { on commit { set x = "y"; } }` → none;
  - `key k { if … }` → `L2-placement`;
  - two `option routers` in the same `if` body → `L2-repeat`;
  - one in the `if` and one in the `else` → none.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: executable-body context (leg 4)".

---

### Task 5: if/elsif/else pairing and switch/case

**Files:**
- Modify: `internal/conf/catalogue/checker.go` or `internal/conf/catalogue/exprstmt.go`
- Test: `internal/conf/catalogue/control_test.go`

**Interfaces:**
- Produces:
  - `elsif` / `else` blocks are accepted only directly after an `if` or `elsif` block in the same body. Otherwise → `L4-pairing`.
  - Inside a `switch` body, each CST statement starting with `case` or `default` is split at the first `:` token boundary into the case value and the following statement. That statement is checked in executable context; a value that is Word text such as `"a":` (a String followed by a Word `:`) must be handled. A case value's type must equal the switch expression's type (`parse_case_statement` :3254). `case` / `default` outside a switch body → `L2-placement` (unchanged).

- [ ] **Step 1: Failing tests.**
  - `TestIfElse`: a valid chain; `else` without `if` → `L4-pairing`; `elsif` after `else` → `L4-pairing`.
  - `TestSwitchCase`: a valid data switch; a numeric case in a data switch → `L4-type`; `default:` with a statement; a nested option checked.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: if/else pairing and switch/case (leg 4)".

---

### Task 6: Corpus extension

**Files:**
- Modify: `internal/conf/catalogue/corpus.go`, `internal/conf/catalogue/corpus_test.go`, `testdata/corpus/dhcpd-verdicts.golden`

**Interfaces:**
- Produces these new families, named so they cannot clash:
  - `expr:<func-or-op>@<context>`: a valid use of each function and operator in a fitting statement (`if`, `option x =`, `set`, inside `on commit` for lease-context functions);
  - `type:<case>@global`: one type error per function's argument and per statement form;
  - `body:<keyword>@<if|on>`: each statement kind inside an `if` and an `on` body;
  - `pair:<case>`: if / elsif / else misuse;
  - `case:<case>`: switch / case typing.
- The agreement rules are unchanged, plus `L4-no-meaning` as an excuse; it must cite its source.

- [ ] **Step 1:** Regenerate with `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/catalogue/ -run TestCorpusAgainstDhcpd -update`. Iterate on fixes, each citing source or a fixture. Never weaken the rules.
- [ ] **Step 2:** Gate including `MOORING_DHCPD=1`. Commit "catalogue: expression corpus with dhcpd verdicts (leg 4)".

---

### Task 7: Leg close-out

**Files:**
- Modify: `docs/design/leg-04-expressions.md` (Status; results; notes for later legs), `README.md` only if a command changed

- [ ] **Step 1:** Full verification:
  - the gate;
  - `go test -count=1 ./...`;
  - `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...`;
  - the expr fuzz target for 60s;
  - counts of functions per type, of Unsupported and no-meaning entries, and of corpus fixtures per family with their accept/reject split.
- [ ] **Step 2:** Set Status to "built, awaiting Dan's review". Commit "leg 4: notes, results, status". Stop.
