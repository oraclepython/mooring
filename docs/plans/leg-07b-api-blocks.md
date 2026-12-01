# Leg 7b: conditionals, events, functions, expression trees — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** API coverage for conditional, event and function blocks with expressions as JSON trees and text, on the 6b/7a pattern.

**Architecture:** An `internal/api/exprjson` codec between `expr.Node` and the JSON shape; block IDs on the 7a group-ID mechanism; a scope-generic block resource in `internal/api/blocks.go`.

**Tech Stack:** Go 1.27, `internal/conf/expr` (parser, formatter, catalogue), the model, the draft pipeline.

**Spec:** `docs/design/leg-07b-api-blocks.md` (binding); architecture §5.5a, §8.2; leg 7a design §2, §6.

## Global Constraints

- **Branch:** `leg/7b-api-blocks` (stacked on `leg/7a-api-regions`). Never commit to `main`. Do not push.
- **ns10 is never touched.** Never read `template/`. No secret in any output; secret sweep covers every new route.
- **Writes:** If-Match; refused writes change nothing; every write route in the route table; natural keys and Mooring IDs only.
- **Render:** ns10-anon render bytes and goldens unchanged; IDs never rendered; `equiv` ignores them.
- **Silent-failure rule:** anything the API accepts that `dhcpd -t` refuses is a defect; new constructs get sem fixtures agreeing with the pinned dhcpd where L3 adds checks.
- **Code rules:** target-agnostic; doc comment on every exported identifier; TDD with a behavioural RED.
- **Gate:** `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/...` on tasks touching `internal/conf`.
- **Commits:** each ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths.

## Review Focus

1. **Expression round trip:** text → tree → text and tree → text → tree are identities (modulo spelling) for every function and operator in the catalogue. Task 1.
2. **A type error deep in a tree** is 422 naming the node path, never 500. Task 1.
3. **Block IDs stable** across unrelated edits, deployment, reconcile of an unchanged block, re-import; never rendered. Task 2.
4. **Event blocks refuse statements outside their subset** (catalogue). Task 3.
5. **Deleting a `define` that is called** is refused. Task 4.

---

### Task 1: Expression JSON codec
`internal/api/exprjson` (+ tests): `Encode(expr.Node) (json.RawMessage, error)`, `Decode(raw json.RawMessage, ctx expr.Type, defs) (expr.Node, error)` accepting a tree or `{"text": …}`; node-path error messages; round-trip property test over the function catalogue. **Commit** `api: expression JSON codec (leg 7b)`.

### Task 2: Block IDs
Model: `ID` on `If`, `Switch`, `On`, `Define` on the group-ID mechanism (assign at import, keep in JSON, derive for older models, carry on reconcile by content then path, unique, never rendered, equiv-ignored, commentCheck copies). Replace 7a's `path:` label with `block:<id>[/elsif/n|/else|/cases/n]`. **Commit** `model: block IDs (leg 7b)`.

### Task 3: Conditional and switch blocks
`internal/api/blocks.go`: list/POST per scope, GET/PATCH/DELETE by ID, nested blocks, `if` with `elsif`/`else` branches (add/remove/reorder branches via PATCH), `switch` with `case`/`default`; bodies' statements/options parsed in context; comments anchor `block:<id>`. **Commit** `api: conditional and switch blocks (leg 7b)`.

### Task 4: Events and functions
`on commit|release|expiry` (statement subset per catalogue); `define name(params) { … }`; delete of a called `define` refused (409 naming callers). **Commit** `api: event and function blocks (leg 7b)`.

### Task 5: Class match expressions as trees
7a's class `match`/`match if`/`spawn with` gain the tree form (request: tree or text; view: both). **Commit** `api: class expressions as trees (leg 7b)`.

### Task 6: Close-out
Batches across blocks and regions, OpenAPI parity, Postman (local only), docs §5/§6, Status "built, awaiting Dan's review". **Commit** `leg 7b: batches, OpenAPI, Postman, notes, status`. Stop.
