# Leg 5a: Typed Region Model, Import, Renderer, Semantic Diff — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Any dhcpd.conf that the leg-2/3/4 checker accepts becomes a typed, region-shaped model, renders back deterministically in ns10's style, and survives import → render → import with an empty semantic diff. The render self-check enforces this on every render.

**Architecture:**
- `internal/conf/model`: region types, per-region item interfaces, typed values, comment anchors, JSON with `model_version`, and `FromFile` import over CST plus the catalogue `Checker`.
- `internal/conf/expr`: gains `Format`.
- `internal/conf/render`: the renderer and `SelfCheck`.
- `internal/conf/equiv`: the semantic diff.

**Tech Stack:** Go 1.27 standard library; Docker only for `MOORING_DHCPD=1` tests.

**Spec:** [docs/design/leg-05a-model-render.md](../design/leg-05a-model-render.md) (binding; read first). Architecture §5.4, §5.5. The catalogue rules in leg-2/3/4 notes. dhcpres §5.8, §6.2, §6.3 (via the architecture doc).

## Global Constraints

- Branch `leg/5a-model-render`; never commit to `main`; do not push.
- Never read, print or quote anything under `template/`. The live-file round-trip test reads it only through code that reports counts and offsets, as `TestLiveRoundTrip` does.
- The TSIG secret appears only in model JSON and rendered text. Never in errors, findings, diffs or test messages: the diff and the self-check mask it.
- The catalogue is the single source of truth for placement. Model types must not allow an item the catalogue refuses in that region, and must allow every one it accepts, enforced by a test.
- dhcpd image `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`; `DOCKER_CONTEXT=default` per command.
- ISC source: `/tmp/claude-1000/-home-daniel-workspace-mooring/e4300635-2046-4400-b860-740873a29a7b/scratchpad/isc-src/dhcp-4.4.3-P1` (re-download per leg-2 plan if missing). Every "order matters / does not matter" decision in the diff cites it.
- Every exported identifier has a doc comment. Gate: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./...` on tasks that render.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths only.

## Review Focus

1. A statement the checker flags but dhcpd accepts (ns10's `ddns-txt`) survives the round trip as `Verbatim` and is listed in the import report. Task 3.
2. Comments: every comment in ns10 and `features.conf` is anchored and rendered back at the same anchor, and the semantic diff compares them. A `section` divider follows its subnet. Tasks 3, 5, 6.
3. Expressions round-trip: `Format` then `Parse` gives an equal AST for every corpus `expr:` fixture, with dhcpd's odd precedence. Task 2.
4. The secret never appears in a diff, a self-check error or a test failure message. Tasks 6, 7.
5. Order: hosts keep file order when rendered. The diff treats host order as irrelevant but option-definition-before-use and class order as relevant, with cites. Task 6.

---

### Task 1: Model types, values and JSON

**Files:**
- Create: `internal/conf/model/model.go`, `values.go`, `items.go`, `comments.go`, `json.go`
- Test: `internal/conf/model/model_test.go`, `json_test.go`

**Interfaces:**
- Produces:
  - Region types `Global`, `SharedNetwork`, `Subnet`, `Pool`, `Group`, `Host`, `Class`, `Subclass`, `Key`, `Zone`, `FailoverPeer`, plus body types `If` (with `Elsif` / `Else`), `Switch` (with cases), `On`, `Define`. Each has its identity fields and `Body []XItem`, where `XItem` is that region's item interface.
  - Item types for every catalogue entry kind that can appear somewhere:
    - `Param`
    - `Option` (with `Value` or `Expr`)
    - `Permit`
    - `Range`, `Hardware`, `FixedAddress`
    - `OptionDefinition`, `OptionSpace`
    - `Set`, `Unset`, `Eval`, `Log`, `Return`, `Break`, `Add`
    - nested regions and bodies
    - `Verbatim{Words []string}` (normalised token texts, never in errors)
  - Typed values with `Canonical() string` and `Equal`.
  - `type Comment struct{ Text string; Kind CommentKind; … }` attached via each item's or region's `Comments` field.
  - `type Model struct{ Version int; Global *Global }`.
  - `func (m *Model) MarshalJSON() / UnmarshalJSON` with a `kind` discriminator; `const ModelVersion = 1`; `Secret` type; `func (m *Model) Masked() *Model`.

- [ ] **Step 1: Failing tests.**
  - `TestItemsMatchCatalogue`: for every region type and every catalogue entry (`catalogue.Entries()`, option statements, expression statements), a model item exists for that region if and only if the catalogue allows it there. Use a reflective registry `model.ItemKindsFor(region)` that you define.
  - `TestJSONRoundTrip`: a hand-built model covering every item kind survives Marshal → Unmarshal → `reflect.DeepEqual`.
  - `TestMaskedHidesSecret`.
  - `TestUnknownVersionRefused`.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "model: region types, values, comments, JSON (leg 5a)".

---

### Task 2: Expression printer

**Files:**
- Create: `internal/conf/expr/format.go`
- Test: `internal/conf/expr/format_test.go`

**Interfaces:**
- Produces: `func Format(n Node) string`.
  - Canonical text with minimal parentheses that still re-parses to an equal AST under dhcpd's precedence (`common/tree.c:3200`). Where dhcpd's precedence is surprising, add parentheses rather than relying on it.
  - Keywords are in their canonical spelling (`pick-first-value`); strings are re-escaped; hex data is written as colon-hex.

- [ ] **Step 1: Failing tests.**
  - `TestFormatRoundTrip`: for every `expr:` fixture text in the corpus generator, plus `TestParseForms` inputs: `Parse(Format(Parse(x)))` equals `Parse(x)`, via a structural AST compare that ignores positions.
  - `FuzzFormat`: for any input that parses, `Format` then `Parse` gives an equal AST.
- [ ] **Step 2:** FAIL → implement → PASS (plus 30s fuzz). Gate. Commit "expr: canonical printer (leg 5a)".

---

### Task 3: Import (CST → model)

**Files:**
- Create: `internal/conf/model/import.go`, `internal/conf/model/anchor.go`
- Test: `internal/conf/model/import_test.go`

**Interfaces:**
- Consumes: `parser.Parse`, `catalogue.NewChecker().Check`, `Registry()`, `cst.Comments`, `expr.Parse`, `catalogue.BodyContext` / `SplitLabel`.
- Produces:
  - `func FromFile(src string) (*Model, *ImportReport, error)`.
  - `type ImportReport struct{ Verbatim []pos.Pos; Findings []catalogue.Finding }` (positions and check IDs only).
  - Import refuses, with a `*pos.Error`, when any finding is one that dhcpd itself rejects. These are the findings other than `L2-unknown` on a statement dhcpd parses as an eval, and other than the no-effect / no-meaning / policy categories, which dhcpd accepts. Decide the precise rule from the corpus agreement categories and document it. Accepted-but-flagged statements become `Verbatim`.
  - Comment anchoring follows design §1. `section` goes to the subnet containing the lowest-address host it preceded, using the host's `fixed-address` inside the subnet's network.

- [ ] **Step 1: Failing tests.**
  - `TestImportNS10`: `testdata/conf/ns10-anon.conf` imports. 34 `Verbatim` items, all `ddns-txt`. The counts of hosts, subnets, zones, keys and comments by kind match the fixture: 2 `before` globals, 2 sections anchored to subnets, 2 `before` options in hosts.
  - `TestImportFeatures`: `features.conf` imports, and every region kind is present.
  - `TestImportRefusesRejects`: a file with `host h { authoritative; }` is refused.
  - `TestImportSecretNotInErrors`.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "model: import from CST with comment anchors (leg 5a)".

---

### Task 4: Renderer

**Files:**
- Create: `internal/conf/render/render.go`
- Test: `internal/conf/render/render_test.go`

**Interfaces:**
- Produces: `func Render(m *model.Model) []byte`.
  - ns10 house style: tab indentation, `{` on its own line under the header, `}` on its own line, one statement per line, and a blank line between top-level blocks. Pick the exact rules by reading `ns10-anon.conf`'s structure.
  - Items are emitted in model order. Values in canonical form; expressions via `expr.Format`.
  - Comments are rendered at their anchors (`before` lines, `inline` after the statement, `trailing` before `}`, `section` before the subnet's first host in file order, `free` at its position, `interior` as `before` on its item: Claude's call, document it).
  - The secret is written here only.

- [ ] **Step 1: Failing tests.**
  - `TestRenderParsesAndChecks`: `Render(FromFile(ns10))` and `Render(FromFile(features))` both parse and pass the catalogue `Check` with only the `Verbatim` findings.
  - `TestRenderDeterministic`: `Render` twice gives identical bytes.
  - `TestRenderStyle`: a small model gives exact expected text (golden in the test).
  - With `MOORING_DHCPD=1`: both renders pass real `dhcpd -t` via `dhcpdtest.Verify`.
- [ ] **Step 2:** FAIL → implement → PASS. Gate including `MOORING_DHCPD=1`. Commit "render: deterministic renderer in ns10 style (leg 5a)".

---

### Task 5: Comment rendering round trip

**Files:**
- Modify: `internal/conf/render/render.go`, `internal/conf/model/anchor.go` as needed
- Test: `internal/conf/render/comments_test.go`

**Interfaces:**
- Produces: each comment kind round-trips. After import → render → import, every comment keeps its text, kind and anchor.

- [ ] **Step 1: Failing tests.**
  - `TestCommentRoundTrip`: for ns10 and `features.conf`, the multiset of (text, kind, anchor path) is identical before and after one render.
  - Cover one case per kind, including a `section` whose host moves to the end of the file in the model: the comment still renders before the subnet's first host.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "render: comments at their anchors (leg 5a)".

---

### Task 6: Semantic diff

**Files:**
- Create: `internal/conf/equiv/equiv.go`
- Test: `internal/conf/equiv/equiv_test.go`

**Interfaces:**
- Produces: `func Diff(a, b *model.Model) []Change`.
  - `type Change struct{ Path string; Kind ChangeKind; Old, New string }`, with secret values masked.
  - Collections are compared as keyed sets where dhcpd's behaviour does not depend on order, and as sequences where it does. Research each in the source and cite it in a comment per collection:
    - hosts (keyed by name);
    - subnets (by network);
    - pools (by range set);
    - classes (does match order matter? see `server/class.c`);
    - statements within one scope (order matters for definitions before use, `if` / `switch`, and `on`);
    - zones and keys (by name).
  - Comments are compared by text, kind and anchor (dhcpres §6.2).

- [ ] **Step 1: Failing tests.**
  - `TestDiffEmptyAfterRoundTrip`: for ns10 and `features.conf`, `Diff(FromFile(x), FromFile(Render(FromFile(x))))` is empty.
  - `TestDiffDetects`: a changed MAC, moved host order (no change), moved class order (a change only if the source says order matters), a changed comment, an added option.
  - `TestDiffMasksSecret`.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "equiv: semantic diff (leg 5a)".

---

### Task 7: Render self-check and acceptance

**Files:**
- Create: `internal/conf/render/selfcheck.go`
- Test: `internal/conf/render/selfcheck_test.go`; extend `internal/conf/parser/live_test.go` or add `internal/conf/model/live_test.go`

**Interfaces:**
- Produces: `func SelfCheck(m *model.Model) ([]byte, error)`.
  - It renders, parses, imports and diffs against `m`.
  - On a non-empty diff it returns an error naming the first changed path, with the secret masked.

- [ ] **Step 1: Failing tests.**
  - `TestSelfCheckPasses` on ns10 and `features.conf`.
  - `TestSelfCheckCatchesRendererBug`: inject a deliberately broken render hook (a test-only option) and assert the self-check error.
  - `TestByteIdenticalSecondRender`: `Render(FromFile(Render(FromFile(x)))) == Render(FromFile(x))`.
  - `TestLiveModelRoundTrip`: it skips without `template/live`. When the live files are present it runs the self-check on them, reporting only counts and the first changed path, never content.
- [ ] **Step 2:** FAIL → implement → PASS. Gate including `MOORING_DHCPD=1`. Commit "render: self-check; acceptance round trip (leg 5a)".

---

### Task 8: Leg close-out

**Files:**
- Modify: `docs/design/leg-05a-model-render.md` (Status, results, notes for 5b and 6), and `README.md` if a command changed

- [ ] **Step 1:** Full verification:
  - the gate;
  - `go test -count=1 ./...`;
  - `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...`;
  - 30s each of the expr fuzzers;
  - the live round trip (PASS, not SKIP);
  - counts of model item kinds and of the ns10 import report.
- [ ] **Step 2:** Set Status to "built, awaiting Dan's review". Commit "leg 5a: notes, results, status". Stop.
