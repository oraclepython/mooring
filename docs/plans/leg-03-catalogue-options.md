# Leg 3: Option Catalogue, Values and Definitions — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Mooring knows every dhcpd 4.4.3-P1 option, checks option statements (placement, value, unknown, defined before use) and option definitions, with file-level context. A corpus proves it agrees with the real `dhcpd -t`.

**Architecture:** This extends `internal/conf/catalogue`:
- `options.go`: option spaces and option definitions, built in from ISC tables;
- `format.go`: a compiler from dhcpd format strings to `Grammar`;
- `optdef.go`: the grammar of `option … code … = TYPE` and `option space`;
- a `Checker` type that holds the per-file option registry.

`Check(f)` stays as a wrapper. The corpus gains option, value and definition fixtures.

**Tech Stack:** Go 1.27 standard library; Docker only for `MOORING_DHCPD=1` tests.

**Spec:** [docs/design/leg-03-catalogue-options.md](../design/leg-03-catalogue-options.md) (binding; read first). Builds on [leg-02-catalogue-statements.md](../design/leg-02-catalogue-statements.md) §3–§6 and §8.

## Global Constraints

- Branch `leg/3-catalogue-options`; never commit to `main`; do not push.
- Never read, print or quote anything under `template/`.
- Findings and errors never contain source text or values.
- Every option entry and every classification cites ISC-DHCP 4.4.3-P1 `file:line`. A NoEffect entry cites the code that overwrites the value.
- ISC source: `/tmp/claude-1000/-home-daniel-workspace-mooring/e4300635-2046-4400-b860-740873a29a7b/scratchpad/isc-src/dhcp-4.4.3-P1`, or re-download `https://downloads.isc.org/isc/dhcp/4.4.3-P1/dhcp-4.4.3-P1.tar.gz` (sha256 `0ac416bb55997ca8632174fd10737fd61cdb8dba2752160a335775bc21dc73c7`) into a scratch directory outside the repo. Never commit ISC source, apart from the extracts in Task 1.
- dhcpd image `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`. Docker only with `DOCKER_CONTEXT=default` set per command.
- The leg-2 public API stays compatible: `Check(f)`, `Finding`, `CheckID`, `Lookup` and `Entries` keep their signatures. New check IDs are added as constants.
- Every exported identifier has a doc comment. Gate: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./...` before the last commit of any task that touches the corpus.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths only.

## Review Focus

1. A value the server always overwrites, such as `option dhcp-lease-time 600;` in a subnet, must be refused as no-effect, citing `server/dhcp.c`. A value the server only fills in when absent, such as `option subnet-mask`, must not be refused. Task 5, `TestOptionNoEffect`.
2. An option used before its `option … code` definition, and a definition inside a subnet, are both refused. Task 3 and Task 4, `TestDefineBeforeUse`, `TestDefinitionScope`.
3. Arrays and records: `option domain-search "a", "b";`, `option routers 192.0.2.1, 192.0.2.2;`, an empty array, and a record option with too few fields. Task 2, `TestFormats`; the corpus.
4. `default` as a switch keyword (`default;`) vs `default domain-name "x";`: the first is refused at statement level, the second is an option statement. Task 4, `TestDefaultDisambiguation`.
5. ns10: `option option-128 code 128 = string;`, `option domain-search …` and the per-host `option dhcp-client-identifier` all pass, and the ns10 fixture still gives exactly 34 `L2-unknown`. Task 4, `TestCheckNS10Fixture`.

---

### Task 1: Option spaces and built-in options

**Files:**
- Create: `internal/conf/catalogue/options.go`, `testdata/isc/dhcp-options.txt` (one `space name code format` row per option across all v4 spaces; the first line comments the extraction command)
- Test: `internal/conf/catalogue/options_test.go`

**Interfaces:**
- Produces:
  - `type OptionSpace struct{ Name string; CodeWidth, LengthWidth int; Unsupported string; Source string }`.
  - `type Option struct{ Space, Name string; Code int; Format string; Meaning, Source string; NoEffect Scope; Unsupported string }`. `Format` is the dhcpd format string verbatim; `NoEffect` is filled in by Task 5.
  - `func BuiltinSpaces() []*OptionSpace` returns `dhcp`, `agent`, `server`, `nwip`, `fqdn`, `vendor-class`, `vendor`, `vsio`, and `dhcp6` / `isc6` marked Unsupported.
  - `func BuiltinOption(space, name string) (*Option, bool)` and `func BuiltinOptionByCode(space string, code int) (*Option, bool)`.
  - The `server` space options are generated from the leg-2 parameter entries (same names and codes per `server/stables.c`), so the two cannot drift.

- [ ] **Step 1: Failing tests.**
  - `TestBuiltinMatchesISC`: the built-in options equal `testdata/isc/dhcp-options.txt` exactly (space, name, code, format).
  - `TestKnownOptions`: `dhcp.routers` has code 3 and format `IA`; `dhcp.domain-search` has code 119; `agent.circuit-id` has code 1; `server.default-lease-time` exists.
  - `TestDhcp6Unsupported`.
- [ ] **Step 2:** FAIL → implement (make the extract with awk over `common/tables.c` and `server/stables.c`) → PASS. Gate. Commit "catalogue: built-in option spaces and options (leg 3)".

---

### Task 2: Format-string compiler

**Files:**
- Create: `internal/conf/catalogue/format.go`
- Test: `internal/conf/catalogue/format_test.go`

**Interfaces:**
- Consumes: the Task 3 (leg 2) primitives in `args.go`.
- Produces: `func FormatGrammar(format string, spaces func(string) bool) (Grammar, error)`.
  - It compiles a dhcpd format string to a Grammar. Its semantics mirror `parse_option_data` / `parse_option_token` (`common/parse.c:4774`, :4940), cited per letter in the comments.
  - `A` makes the preceding element a comma-separated array of at least one; `a` repeats the last element; `o` makes the rest optional.
  - `E<space>.` means encapsulation and accepts what dhcpd accepts for an encapsulated option in config (check the source).
  - `N<enum>.` takes enum values from the source tables.
  - `spaces` reports whether a space name exists, for `E`.
  - Unknown letters return an error, so a test catches any built-in format the compiler doesn't understand.

- [ ] **Step 1: Failing tests.**
  - `TestEveryBuiltinFormatCompiles` compiles every format in `testdata/isc/dhcp-options.txt` without error. Unsupported spaces are excluded.
  - `TestFormats` is table-driven, with at least 2 accepted and 2 rejected inputs per letter and per modifier, taken from what the cited ISC code accepts:
    - `IA`: `192.0.2.1` ok, `192.0.2.1, 192.0.2.2` ok, `` (empty) err, `192.0.2.1,` err;
    - `t`: `"x"` ok, `x` per source;
    - `X`: `01:02:0a` ok and `"text"` ok;
    - `f`: `on` ok;
    - `D`: `"a.example", "b.example"` ok;
    - `BBS`: `1 2 300` ok, `1 2` err;
    - `L`: `4294967295` ok, `4294967296` err.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: dhcpd format-string compiler (leg 3)".

---

### Task 3: Option definitions and option spaces (grammar and registry)

**Files:**
- Create: `internal/conf/catalogue/optdef.go`, `internal/conf/catalogue/registry.go`
- Test: `internal/conf/catalogue/optdef_test.go`

**Interfaces:**
- Produces:
  - `func ParseOptionDefinition(words []lexer.Token) (space, name string, code int, format string, err error)`. It handles the tokens after `option` for the `[space.]name code N = TYPE` form and converts TYPE to a dhcpd format string as `parse_option_code_definition` does (`common/parse.c:1537`).
  - `func ParseOptionSpace(words []lexer.Token) (*OptionSpace, error)` handles `option space NAME [code width N] [length width N] [hash size N]` (`parse_option_space_decl`).
  - `type Registry struct{…}` is the per-file view: `func NewRegistry() *Registry` (built-ins only), `(*Registry) Option(space, name string) (*Option, bool)`, `(*Registry) Space(name string) (*OptionSpace, bool)`, `(*Registry) Define(o *Option) error` and `(*Registry) DefineSpace(s *OptionSpace) error`.
  - `Define` refuses to redefine a **built-in** option unless the definition is identical. That is the recommended answer to open question 1 in the leg notes §3. If Dan rules otherwise, adjust it before Task 6. It also refuses a code clash in the same space, citing what dhcpd does.

- [ ] **Step 1: Failing tests.**
  - `TestParseDefinition`, for each TYPE form with its expected format string:
    - `option option-128 code 128 = string;` → `X`;
    - `= text` → `t`;
    - `= ip-address` → `I`;
    - `= array of ip-address` → `IA`;
    - `= { unsigned integer 8, ip-address }` → `BI`;
    - `= encapsulate foo` → `Efoo.`;
    - `= domain-list compressed` → `Dc`;
    - `= signed integer 16` → `s`;
    - plus bad forms (`code 256` for an 8-bit space, unknown type) → error.
  - `TestParseSpace`.
  - `TestRedefineBuiltin`: an identical definition is ok, a changed one is an error.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: option definitions, spaces, registry (leg 3)".

---

### Task 4: Checker with option statements

**Files:**
- Create: `internal/conf/catalogue/checker.go`
- Modify: `internal/conf/catalogue/check.go` (`Check(f)` becomes `NewChecker().Check(f)`), `internal/conf/catalogue/declarations.go` (the `option`, `supersede`, `default`, `prepend`, `append` entries stop being Deferred)
- Test: `internal/conf/catalogue/checker_test.go`, plus extend `check_test.go`

**Interfaces:**
- Consumes: `Registry`, `FormatGrammar`, `ParseOptionDefinition`, `ParseOptionSpace`.
- Produces:
  - `type Checker struct{…}`; `func NewChecker() *Checker`; `func (c *Checker) Check(f *cst.File) []Finding`.
  - `func (c *Checker) CheckStatement(words []lexer.Token, block bool, scope Scope) []Finding` is the per-statement check leg 6 uses. It applies the same order as the file walk, with a fresh repeat state per call. Document that file-level repeat checks need `Check`.
  - New `CheckID` constants:
    - `L3-unknown-option`
    - `L3-undefined`: the option is defined later in the file, so it is used before its definition (R11)
    - `L3-value`
    - `L3-definition`: a bad or illegal definition
    - `L3-scope`: a definition or space declaration not at global scope
    - `L3-no-effect`
    - `L3-unsupported`

  How statements are handled:
  - `option NAME VALUE` and `supersede` / `default` / `prepend` / `append NAME VALUE` resolve NAME through the Registry (a bare name means the `dhcp` space; otherwise `space.name`), then check placement (AllDeclScopes; Key, Zone and FailoverPeer are rejected) and the value via `FormatGrammar`.
  - The `NAME = …` expression form gets its placement checked and its value deferred.
  - `option space …` and `option … code …` are allowed only at Global and update the Registry in file order.
  - `default` with no option name (`default;`) keeps leg 2's `L2-placement`.

- [ ] **Step 1: Failing tests.**
  - `TestOptionStatements`, input → exact `Finding.String()` list:
    - `option routers 192.0.2.1;` → none;
    - `option frobnitz 1;` → `L3-unknown-option`;
    - `option routers banana;` → `L3-value`;
    - `subnet … { option routers 192.0.2.1; }` → none;
    - `key k { …; option routers 192.0.2.1; }` → `L2-placement` (unchanged from leg 2);
    - `option routers = concat("a");` → none (deferred).
  - `TestDefineBeforeUse`: `option foo 1; option foo code 200 = unsigned integer 8;` → `L3-undefined` on the first; the reversed order gives none.
  - `TestDefinitionScope`: `subnet … { option foo code 200 = text; }` → `L3-scope`.
  - `TestDefaultDisambiguation`.
  - `TestCheckStatementMatchesFileWalk`: for each input in the leg-2 `TestCheckCases`, `CheckStatement` over a single statement gives the same findings as `Check`.
  - `TestCheckNS10Fixture` is unchanged and must still pass (exactly 34 `L2-unknown`).
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: Checker with option statements and definitions (leg 3)".

---

### Task 5: No-effect analysis for options

**Files:**
- Modify: `internal/conf/catalogue/options.go` (`NoEffect`, `Meaning`, `Source` on the affected options)
- Test: `internal/conf/catalogue/options_test.go`

**Interfaces:**
- Produces: the `NoEffect` scopes on built-in options that the server **always** overwrites in every reply path that uses the configured value (`ack_lease`, `dhcpinform`, the bootp reply), each citing the overwrite site. Options the server only fills in when absent keep `NoEffect` at 0, with a Meaning that says so. The Checker emits `L3-no-effect` for them.

- [ ] **Step 1: Research.**
  - For each `DHO_*` that `server/dhcp.c` or `server/bootp.c` sets, deletes or overwrites, read the surrounding code and decide whether a configured value can ever survive.
  - Candidates: `dhcp-message-type`, `dhcp-lease-time`, `dhcp-renewal-time`, `dhcp-rebinding-time`, `subnet-mask`, `dhcp-server-identifier`, `dhcp-message`, `dhcp-requested-address`, `dhcp-parameter-request-list`, `dhcp-client-identifier`, `host-name`, `routers`.
  - Mark anything you cannot decide with `// UNSURE:` and list it in the report; never guess.
- [ ] **Step 2: Failing tests.** `TestOptionNoEffect`:
  - `dhcp-message-type` and `dhcp-lease-time` have NoEffect covering every declaration scope and cite `server/dhcp.c`;
  - `subnet-mask`, `routers` and `domain-name-servers` have NoEffect 0;
  - the checker gives `L3-no-effect` for `subnet … { option dhcp-lease-time 600; }`.
- [ ] **Step 3:** FAIL → implement → PASS. Gate. Commit "catalogue: option no-effect analysis (leg 3)".

---

### Task 6: Corpus extension

**Files:**
- Modify: `internal/conf/catalogue/corpus.go`, `internal/conf/catalogue/corpus_test.go`, `testdata/corpus/dhcpd-verdicts.golden`

**Interfaces:**
- Produces three new fixture families, all in the existing golden with names that cannot clash:
  - `option:<space>.<name>@<scope>`: each supported built-in option × the 8 declaration scopes plus Key, Zone and FailoverPeer. Each uses a generated sample value from its format. Write a `SampleValue(format string) string` helper that has its own unit test proving every built-in format's sample is accepted by `FormatGrammar`.
  - `value:<format>:good|bad@global`: a good and a bad value per distinct built-in format, applied to a representative option that has that format.
  - `def:<type>@<scope>`: one definition per TYPE form at Global and inside a subnet; plus `def-use-before@global` and `def-redefine-builtin@global`.
- The agreement rules are unchanged. A dhcpd reject must be refused. A dhcpd accept may be refused only for NoEffect, Unsupported, or the leg-3 Registry policy (redefining a built-in, open question 1). The policy case cites the leg notes.

- [ ] **Step 1:** Regenerate the golden with `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/catalogue/ -run TestCorpusAgainstDhcpd -update`. Iterate on catalogue or format fixes until `TestCorpusAgreement` passes. Each fix cites source or a fixture. Never weaken the rules.
- [ ] **Step 2:** Gate including `MOORING_DHCPD=1`. Commit "catalogue: option corpus with dhcpd verdicts (leg 3)".

---

### Task 7: Leg close-out

**Files:**
- Modify: `README.md`, `docs/design/leg-03-catalogue-options.md` (Status; notes for later legs)

- [ ] **Step 1:** Update the README if any command changed.
- [ ] **Step 2:** Full verification:
  - the gate;
  - `go test -count=1 ./...`;
  - `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...`;
  - counts of options per space, of NoEffect options, and of corpus fixtures with their accept/reject split.
- [ ] **Step 3:** Set Status to "built, awaiting Dan's review". Commit "leg 3: README, notes, status". Stop.
