# Leg 4: expressions, conditional and event blocks — design notes

Status: **built, awaiting Dan's review**, 2026-11-19. Branch `leg/4-expressions`.
Implements §5.5a of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)) on top of
legs 2 and 3 (catalogue, Checker, option registry). The task plan is
[docs/plans/leg-04-expressions.md](../plans/leg-04-expressions.md).

The markers are the same as in earlier documents: **(Dan)** and
**(Claude's call)**.

## 1. Scope

In:

- **Expression parser and typed tree** (`internal/conf/expr`). This is the
  dhcp-eval(5) language as dhcpd 4.4.3-P1 parses it (`common/parse.c`
  `parse_expression` :4463, `parse_non_binary` :3554), producing typed nodes:
  - boolean, data, numeric and "any" (variable references, function calls);
  - all 64 operators of `enum expr_op` (`includes/tree.h`) that the parser
    can produce;
  - binary operators with dhcpd's precedence.
- **Function catalogue.** Each function and operator has its argument types,
  result type, meaning and source.
  - Type errors are refused (`L4-type`), as dhcpd does when, for example, a
    data expression is given where a boolean one is required.
  - A function used where it has no meaning is refused (`L4-no-meaning`),
    with a source cite. Example: `leased-address` outside a lease context.
    The method is the same as legs 2 and 3: only where the source proves the
    function can never yield a value in that place.
- **Executable bodies** (the leg-3 review note).
  - The bodies of `if` / `elsif` / `else`, `switch` / `case` / `default`,
    `on commit|release|expiry` and `define` are parsed by dhcpd's
    `parse_executable_statements` (:2079). They accept only executable
    statements: options, parameters, `set` / `unset` / `eval` / `log` /
    `return` / `break` / `add`, nested conditionals and events.
  - Declarations such as `host` and `subnet` are rejected there (probed:
    `if … { host h { } }` → dhcpd rejects).
  - The Checker gains an **executable context**: a flag carried with the
    enclosing declaration scope. Placement inside a body therefore uses both
    the parent scope's rules and the executable-statement rules.
    `CheckStatement` gains the flag once, in this leg.
- **Statement forms that carry expressions:**
  - `option NAME = data-expr`, `set var = expr`, `eval expr`;
  - `log (priority, data)`, `return expr`;
  - class `match if bool`, `match data`, `spawn with data`, subclass data;
  - `if bool`, `switch (data|numeric)`, `case expr:`.
- **if / elsif / else pairing** across CST blocks: `else` / `elsif` must
  follow an `if` or `elsif` block in the same body.
- **switch / case:** Mooring's lexer keeps `case "a":` as a token run, so the
  checker splits `case EXPR: STATEMENT` and `default: STATEMENT` itself. dhcpd
  does not check a case value's type (`parse_case_statement` :3254): a value
  whose type differs from the switch expression's is accepted but never
  matches (`find_matching_case`, execute.c:1054-1098), so Mooring refuses it
  as `L4-no-meaning`.
- **Corpus families:**
  - one valid use of each operator or function, and a type error for each;
  - executable-body placement: each statement kind inside `if` and `on`;
  - if / elsif / else misuse;
  - switch / case typing.

Out: what expressions mean for inheritance and effects (leg 5 reports them as
"conditional"), and DNS-update expressions (`ns-update`, `update`, …), which
dhcpd 4.4.3-P1 no longer accepts (probed: rejected). They are catalogued as
Unsupported with a clear message.

**Accepted when** (architecture §13): every function and operator has a
fixture; type errors are refused; the corpus agrees with dhcpd wherever dhcpd
rejects; every "no meaning" refusal cites its source.

## 2. Settled with Dan (2026-11-19)

1. **`execute`.** ns10's dhcpd is built with `execute` support (probed:
   `on commit { execute ("/bin/true", "x"); }` is accepted). It runs
   arbitrary programs on the dhcpd host when a lease event happens.
   **Decided (Dan): Unsupported (refused everywhere).** A configuration the API
   can write must never be able to run commands on ns10. That is the spirit
   of anti-goal 6, which limits what any Mooring component can make the host
   do. If you ever need it, it could come back as a separate, explicit
   feature.
2. **`define` (user functions) and `return`.** dhcpd accepts them (probed).
   **Decided (Dan): support them** (target-agnostic, full grammar, G4), with
   the function's parameters typed "any" and calls type-checked by arity only.
   The alternative is to mark them Unsupported to keep the language smaller.

## 3. Results (built 2026-11-19)

- dhcpd's operator precedence is not arithmetic: `1 + 2 * 3` parses as
  `(1 + 2) * 3` (common/tree.c:3200 `op_precedence`, used at parse.c:4633).
  Mooring mirrors it.
- dhcpd never lexes a minus operator (common/conflex.c:687-691): a lone `-` is
  a number and subtraction never parses. Mooring mirrors it. dhcpd reads the
  number with `atoi` (common/parse.c:4201), so a lone `-` is 0
  (`encode-int(-, 8)` passes `dhcpd -t`, probed); Mooring reads it as 0 too.
- The 306 conflex keywords (`intern()`, common/conflex.c) cannot be variable
  or function names; `check` accepts only the `default` collection; `pick` is
  an alias of `pick-first-value`; the test is `defined (x)`, not
  `variable-exists`.
- Functions that need a run-time context are refused as L4-no-meaning where
  that context can never exist:
  - needs a packet: `known`, `packet`, `filename`, `server-name`, `option`,
    `config-option`;
  - packet or lease: `hardware`;
  - lease: `leased-address`, `lease-time`, `host-decl-name`;
  - never in dhcpd.conf: `client-state`.

  Examples: packet functions in `on expiry`; lease functions in a class match
  unless the file uses `check`.
- Bodies of if/elsif/else, switch, `on` and `define` accept only executable
  statements; declarations there are refused. `on` bodies replace the context
  (`on expiry` has no packet); `on` resets the define context (its handlers
  run later with no result).
- Mooring refuses some things dhcpd accepts, each because they can never do
  anything (L4-no-meaning / no-effect, with source cites): calls to undefined
  functions, wrong argument count for a user function, `return` outside
  `define`, a boolean `switch`, a case value whose type differs from the
  switch, statements before the first case, duplicate case values and
  defaults.
- Stricter than dhcpd (refused on purpose, as junk rather than meaning):
  - negative hex bytes (`-1:02`), which dhcpd's `parse_cshl` converts with
    `convert_num` (common/parse.c:3454);
  - option names with spaces around the `.` (`option foo . bar`);
  - expressions nested deeper than 400 levels (Mooring's recursion limit;
    dhcpd has none);
  - numeric overflow: a number that does not fit 64 bits is a syntax error
    (dhcpd's `atoi` silently wraps it; an over-long number passes `dhcpd -t`,
    probed).
- `add "CLASS"` must name a class declared earlier in the file
  (case-sensitive; dhcpd checks at parse time).
- `execute` is refused everywhere (Dan). `log (fatal, ...)` is refused
  everywhere: at global scope it makes `dhcpd -t` fail (statements there run
  at startup, server/dhcpd.c:1087), elsewhere it stops the running server on
  the first matching packet (controller ruling, for Dan to confirm).
- DNS-update expressions (`ns-update`, `update`, `delete`) are not accepted by
  dhcpd 4.4.3-P1 and are Unsupported.

## 4. Notes for later legs

- Leg 5: conditional and event statements are reported as "conditional" for
  inheritance/effects (architecture §5.5a); the context map (packet/lease per
  position) is in the catalogue `Context` type.
- Leg 6: `CheckStatement(words, block, ctx)` is a pre-check; define-before-use,
  add-class-before-use, repeats and pairing need `Check` over the whole
  rendered file.
- The context map is exported: `DeclContext(scope)` for a declaration
  scope, `BodyContext(parent, header)` for each enclosing block header in
  turn (the file walk uses the same pair). A switch body's `Context.Switch`
  is its case type; `SplitLabel` splits a case or default label off a
  switch-body item, and `CheckStatement` checks label and statement in such a
  context.
- There is no expression printer yet, and the Checker keeps no expression
  AST: leg 5 must re-parse the value of `option x = expr` (and any other
  expression it needs) with `expr.Parse`.
- Corpus: a reject fixture only proves Mooring refuses, not that the intended
  check fired.

## 5. Confirmed by Dan (2026-11-20)

- `log (fatal, …)` is refused everywhere, not only in the global scope:
  anywhere else it stops the running server on the first matching packet,
  which is the same reasoning as the `execute` decision.
