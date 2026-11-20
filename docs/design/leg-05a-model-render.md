# Leg 5a: typed region model, import, renderer, semantic diff — design notes

Status: **built, awaiting Dan's review**, 2026-11-20. Branch `leg/5a-model-render`.
Implements §5.4 and §5.5 of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)), including the
render self-check Dan added in leg 1. The task plan is
[docs/plans/leg-05a-model-render.md](../plans/leg-05a-model-render.md).

The markers are the same as in earlier documents: **(Dan)** and
**(Claude's call)**.

## 0. Splitting leg 5 (Dan, 2026-11-20)

Architecture leg 5 bundles the typed model, import, renderer, semantic diff,
self-check, inheritance, references, containment and the core checks. That is
twice the size of leg 4. **Decided (Dan): split into two legs, each with its own branch, plan, review and PR:**

- **Leg 5a (this document): model and round trip.** Typed region model, import
  from CST, expression printer, renderer, semantic diff, render self-check, and
  model JSON with a version number. **Accepted when:** the ns10 fixture goes
  import → render → import and the semantic diff is empty; a second render is
  byte-identical to the first; the self-check passes on ns10 and on
  `features.conf`; and the rendered files pass `dhcpd -t`.
- **Leg 5b: semantics.** Inheritance taken from the 4.4.3-P1 source with cites;
  references, containment and the core checks C1 and C3–C9; and the items left
  open by legs 2–4 for leg 5:
  - harmful-but-sent options;
  - `lease-id-format` / `db-time-format` outside the global scope;
  - contradictory pairs;
  - groups that hold only hosts;
  - `authoritative` in a group applying only to later subnets;
  - conditional reporting.

## 1. The model (Claude's call)

Package `internal/conf/model`:

- **One Go type per region.** The regions are Global, SharedNetwork, Subnet,
  Pool, Group, Host, Class, Subclass, Key, Zone and FailoverPeer, plus the
  executable bodies If, Switch, On and Define.
- **Each region holds an ordered `Body []Item`.** `Item` is a sum type
  restricted per region: in Go, a per-region interface with a marker method,
  implemented only by the item types the leg-2/3/4 catalogue allows there. So
  a Subnet cannot be put in a Host by construction. That guarantee covers
  item *types* only: the generic `Param` and `Permit` (which carry any
  keyword as a string), free-text names, `Verbatim` words and comment text
  are not checked by the type system, so `Param{Name: "authoritative"}` can
  be put in a Host. Those rely on the catalogue checker, which `SelfCheck`
  re-runs on the rendered text (with `Model.Validate` refusing missing
  parts first). The catalogue stays the single source of truth: a test
  cross-checks every type's allowed items against `catalogue.Lookup` scopes.
- **Identity fields are typed fields, not statements.** Subnet network/netmask,
  Host name, Pool (no name; identified by its ranges), Class / Subclass name and
  data, Key / Zone name, FailoverPeer name, and SharedNetwork name.
- **Items:**
  - `Param` (catalogue parameter plus typed value);
  - `Option` (space, name, plus a typed value from its format, or an
    expression);
  - `Permit`;
  - `Range`, `Hardware`, `FixedAddress`;
  - `OptionDefinition`, `OptionSpace`;
  - `Set`, `Unset`, `Eval`, `Log`, `Return`, `Break`, `Add`;
  - nested declarations and bodies;
  - `Verbatim`: a statement the checker reports but dhcpd accepts and ignores,
    such as ns10's `ddns-txt = "…";` lines. It is kept losslessly so the
    round trip holds and leg 6 can decide (after the DNS test Dan asked for)
    whether import drops them.
- **Values are typed and canonical.** IPs, MACs, numbers, flags, enums, strings
  and hex data each have a canonical rendering. Comparison is by value, not by
  source text. The first deployment therefore shows a textual diff and an empty
  semantic diff (dhcpres §6.3, carried over).
- **Comments are anchored, per leg-1 §5 and leg-2/3/4 notes:**
  - `before`, `inline` and `trailing` go to the item or region.
  - `free` goes to Global, at its position among the items.
  - `section` goes to the Subnet that contains the lowest-address host it
    preceded (dhcpres §5.8), falling back to that host when no subnet contains
    it.
  - `interior` goes to the item it sits in (Dan: the upper layer associates
    it).
  - A comment between an Allman-style header and `{` is the block's inline
    comment (leg-1 §9).
- **JSON with a `model_version`** (architecture §6.3). Items are encoded with a
  `kind` discriminator, and the encoding round-trips. The TSIG secret is a
  `Secret` type: it is present in the JSON (the model is the storage format)
  and masked by an explicit `Masked()` copy for anything shown (leg 6).

## 2. Import, render, diff, self-check (Claude's call)

- **Import** (`model.FromFile`): CST → catalogue `Check` → model. A finding that
  dhcpd itself would reject refuses the import. ns10's 34 `L2-unknown`
  `ddns-txt` lines become `Verbatim` and are listed in the import report.
- **Expression printer** (`expr.Format`): canonical text that re-parses to the
  same AST. This was missing after leg 4 (leg-4 notes §4).
- **Renderer** (`internal/conf/render`):
  - Deterministic, in **ns10's house style**: tabs, braces on their own lines,
    one statement per line, and a blank line between top-level blocks.
  - Items are emitted in model order, which preserves file order. New items
    are placed by the API (leg 6), not re-sorted here.
  - Comments are rendered at their anchors.
  - The secret is written only here.
- **Semantic diff** (`internal/conf/equiv`):
  - Compares two models as sets where dhcpd's behaviour is order-independent
    and as sequences where order matters. Which is which is taken from the
    source and cited per collection.
  - For example, statements in one scope are order-sensitive for definitions
    before use, and class match order can matter. Hosts are matched by key.
  - Comments are compared by text, position and anchor (dhcpres §6.2).
- **Render self-check** (`render.SelfCheck`, Dan, architecture §5.5): render →
  parse → import → semantic diff against the source model. It must be empty, or
  the result is an internal error naming the first differing entity, with the
  secret masked.

## 3. Settled with Dan (2026-11-20)

1. Leg 5 is split into 5a and 5b as in §0 (Dan).
2. ns10's `ddns-txt` lines stay as `Verbatim` until leg 6 decides from the DNS
   test (Dan).

## 4. Results (built 2026-11-20)

- Acceptance holds: the anonymised ns10 fixture, `features.conf`, `crlf.conf`
  and (locally) ns10's raw live file import → render → import with an empty
  semantic diff; a second render is byte-identical; the self-checked renders
  pass real `dhcpd -t` 4.4.3-P1. Rendering ns10 reproduces the source exactly
  except that hex digits come out lower-case.
- Import refuses any checker finding except no-op statements dhcpd parses as
  an eval, which become `Verbatim` (ns10: the 34 `ddns-txt` lines).
- Expression printer: `Format(n, ctx) (string, error)` decides grouping from
  the tree alone (dhcpd's precedence and number-vs-hex context simulated) and
  returns an error rather than ever printing text that re-parses differently.
- Semantic diff: hosts, subnets, shared networks, zones and subclasses are
  compared as keyed sets; classes, pools, keys, failover peers, named groups
  and statements as sequences, because dhcpd's behaviour or its parse-time
  name lookups depend on their order (cites in `internal/conf/equiv`).
- Comments: every kind round-trips with text, kind and anchor; comments on
  switch labels are allowed only where they re-import to the same anchor
  (`Render` refuses drift-prone ones).
- The live model round trip skips sanitized copies (their placeholder secret
  is not valid base64).

## 5. Notes for later legs

- Leg 5b: inheritance, references, containment, core checks C1/C3–C9, and the
  open items listed in §0.
- Leg 6: per-item JSON is `MarshalItem` / `MarshalItemMasked` /
  `UnmarshalItem`; anonymous Group and Pool have no natural key (needs a
  positional or derived key); a decoded model must pass the catalogue Checker
  before render; `Format` errors must surface as API errors; a pool range edit
  shows as Removed+Added in the diff.
- Leg 6: the `ddns-txt` Verbatim decision follows the container DNS test
  (Dan).
- Leg 6: only `SelfCheck` output is ever written to disk (staging, swap,
  backups); never the bare `Render` output, never client-supplied text.
- Leg 6: masked-secret input policy (**provisional** — proposed in the
  leg-5a final review; Dan decides at leg 6, the alternative being that
  `[REDACTED]` means "keep the stored secret"):
  a write (PUT/POST/PATCH) whose decoded body holds a `Secret` equal to
  `Redacted` ("[REDACTED]") anywhere, however deeply nested, is refused
  with a 4xx; it never means "keep the stored secret" (that would need a
  stable address for the secret, which ordinal paths are not) and is never
  stored. A client changing a key must send the real secret. The
  nested-secret mask test (`TestMaskedNestedSecret`) pins that every
  shown form masks a secret inside Group → Key.
- Leg 6: ordinal path suffixes (`#n`, as in `equiv.Diff` paths and anchors
  for anonymous Groups and Pools) are positions, not stable addresses: they
  shift when a sibling is inserted or removed, so the API must not use them
  as resource identifiers or as edit targets across requests.
- Leg 6: decoded models are validated (`Model.Validate`, called by
  `UnmarshalJSON` / `UnmarshalItem`; `Render`, `equiv.Diff` and
  `expr.Format` return errors, never panic, on malformed hand-built trees).
- Leg 6: numbers at dhcpd's atoi sites (failover port, peer port, idle
  limits, mclt, split, load balance max seconds, lease limit, allow after
  epoch) are decimal only (`catalogue.Decimal`, model `ShapeDecimal`); option
  format numbers keep convert_num's 0x / leading-0 octal reading.

## 6. Approved by Dan (2026-11-20)

Leg 5a and the rulings made during the build were approved. The masked-secret
input policy stays open for leg 6.
