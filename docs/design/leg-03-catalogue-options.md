# Leg 3: option catalogue, option values, option definitions — design notes

Status: **built, awaiting Dan's review**, 2026-11-19. Branch
`leg/3-catalogue-options`. Implements §5.2 of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)) for options:
dhcp-options(5), wire types, and custom option definitions (R11). Builds on
leg 2 ([leg-02-catalogue-statements.md](leg-02-catalogue-statements.md)).
The task plan is
[docs/plans/leg-03-catalogue-options.md](../plans/leg-03-catalogue-options.md).

The markers are the same as in earlier documents: **(Dan)** and
**(Claude's call)**.

## 1. Scope

In:

- **Option catalogue:** every option dhcpd 4.4.3-P1 knows, per option space,
  with code, value format, meaning and source:
  - `dhcp` (119 options compiled into ns10's binary, `common/tables.c`; see §4);
  - `agent` (6, `server/stables.c`);
  - `nwip` (11), `fqdn` (8), `vendor-class`, `vendor`, `isc` (2);
  - `server` (the leg-2 parameters, also writable as
    `option server.<name> …`).

  DHCPv6 spaces are Unsupported: `dhcp6`, `isc6` and `vsio`. Ruling: listing
  `vsio` as supported was a slip; it is the DHCPv6 vendor-identified space
  (`common/tables.c:1076`), reached only through `dhcp6.vendor-opts`
  (`common/tables.c:402`). The dhcp count (119) differs from the raw tally of
  the source table because an `#if 0` block there is not compiled in.
- **Option values:** a compiler from dhcpd format strings (`I`, `t`, `X`,
  `L`/`l`/`S`/`s`/`B`/`b`, `f`, `D`, `d`, `E`, `A`/`a`, `o`, `6`, `N`, `Z`,
  `c`, …) to argument grammars. It mirrors `parse_option_data` and
  `parse_option_token` (`common/parse.c` :4774, :4940).
- **Option definitions and spaces:**
  - `option space NAME […];` (`parse_option_space_decl`);
  - `option [space.]NAME code N = TYPE;` (`parse_option_code_definition`,
    `common/parse.c:1537`).

    The types are `boolean`, `[signed|unsigned] integer 8|16|32`,
    `ip-address`, `ip6-address`, `text`, `string`,
    `domain-list [compressed]`, `encapsulate SPACE`, `zerolen`, records
    `{ … }` and `array of …`.

    Both are allowed **only at global scope** (`server/confpars.c:718`,
    :734).
- **Option statements:** `option NAME VALUE;` and
  `supersede` / `default` / `prepend` / `append NAME VALUE;`, with placement,
  value grammar, unknown options, and use before definition (R11). An unknown
  option is a dhcpd error (`server/confpars.c:765`).
- **File context:** custom spaces and definitions extend the catalogue for the
  rest of that file, in order. That turns `Check(f)` into a `Checker` (leg-2
  notes §8); `Check(f)` stays as a wrapper.
- The per-statement check that leg 6 needs (leg-2 notes §8), exported from
  the `Checker`.
- Corpus extension and dhcpd agreement for all of the above.

Out:

- `option NAME = <expression>;` and other expression forms: the placement is
  checked here, but the expression itself is parsed in leg 4.
- What options mean for inheritance and effects: leg 5.
- `send` and the client-only statements: Unsupported, because Mooring
  manages the server.

**Accepted when** (architecture §13, as leg 2, for options): every option ×
scope fixture, every value-format fixture (one good and one bad value per
format) and every definition fixture agrees with dhcpd wherever dhcpd
rejects. Every "accepted but no effect" entry cites its source.

## 2. "No effect" for options (Claude's call: proposed method)

dhcpd sends configured options to clients, but `server/dhcp.c` overwrites
some of them for every reply: `dhcp-message-type`, and `dhcp-lease-time` from
the lease-time parameters (:1635, :3349). Others are only filled in or
filtered. In 4.4.3 `subnet-mask` (and `routers`, `host-name`) are filled in
only when absent, while `dhcp-renewal-time` / `dhcp-rebinding-time` are kept
if valid and dropped otherwise (`server/dhcp.c:3366-3392`); nothing is
computed. A configured value that the server **always**
overwrites has no effect, so Mooring refuses it, as in leg 2. A value the
server only fills in when it is absent has effect, so Mooring accepts it.
Each classification cites the code in `ack_lease` / `dhcpinform` /
`bootp` that proves it. `dhcp-client-identifier` inside a `host` block is a
match key, not an option sent to the client; that is recorded in its
Meaning and handled by the leg-5 model.

## 3. Settled with Dan (2026-11-19)

1. **Redefining a built-in option.** dhcpd lets
   `option domain-name code 15 = text;` replace a standard option silently
   (`server/confpars.c:745-756`). **Decided (Dan):** Mooring refuses to
   redefine a built-in option unless the definition is identical. A changed
   type changes what every existing statement means. ns10's
   `option-128` / `option-129` define codes that are not built in, so they
   are unaffected.
2. **`option server.<parameter>`.** dhcpd also accepts parameters in option
   syntax. **Decided (Dan):** accept it, with the same placement and no-effect
   rules as the plain form; leg 5 renders the plain form. Alternatively,
   refuse the option form to keep one spelling.

## 4. Results (built 2026-11-19)

- Only `dhcp-message-type` and `dhcp-lease-time` are NoEffect, in every
  declaration scope. A configured value still reaches BOOTP replies and
  leasequery DHCPLEASEUNKNOWN (`server/bootp.c:147` / `:256`,
  `server/dhcpleasequery.c:488`), but never a DHCP client.
- `option server.authoritative` is NoEffect: `SV_AUTHORITATIVE` is never
  read. Plain `authoritative` works.
- The catalogue follows ns10's compiled binary. All 23
  `#if defined(RFC…_OPTIONS)` dhcp options are included (probed with
  `dhcpd -t` on the pinned image). The `#if 0` block (`pxe-undefined-1..8`,
  `pxelinux-magic`; codes 128+) is not, which is why ns10's option-128/129
  definitions are valid.
- A bare `option NAME;` is a dhcpd error (`common/parse.c:4924`); Mooring
  reports L3-value.
- Registry-policy refusals beyond Dan's built-in decision (same rationale:
  each silently changes the meaning of existing statements): a code outside
  the space's code width, a code clash in a space, duplicate or malformed
  space declarations.
- A second `option` / `supersede` / `default` of the same option in one scope
  is L2-repeat (`prepend` / `append` combine and are exempt). Plain
  parameter X and `option server.X` share one key.
- Record formats with an array in the middle (for example
  `{ array of ip-address, text }`, format "Iat") are accepted by dhcpd
  (`common/parse.c:1762`) but refused by Mooring as a policy: arrays must come
  last.
- The leg-1 parser now keeps `option … code … = [array of] { … };` record
  definitions as one statement.

## 5. Notes for later legs

- Leg 4 must add an executable-body context: statements inside `if` / `elsif`
  / `else` / `on` / `switch` bodies are skipped today, but dhcpd rejects, for
  example, unknown options there. Plan the `Scope` / `CheckStatement`
  extension once, so the signature does not change twice.

- Leg 5: options sent but harmful or pointless when configured
  (`option-overload`, `dhcp-requested-address`, `agent.*`, `associated-ip`)
  are accepted by L3; consider a separate refusal rule.
- Leg 5: `dhcp-client-identifier` in a host is the host match key
  (`common/mdb.c`), not an option sent to the client.
- Corpus: 32-bit overflow for `L`/`l` formats is refused under leg 2's
  "stricter on junk" ruling and is not corpus-exercised; one sample per
  format.

## 6. Confirmed by Dan (2026-11-19)

- A configured `dhcp-lease-time` / `dhcp-message-type` is "no effect"
  although it still appears in BOOTP and leasequery replies: no DHCP client
  ever receives it.
- `option-overload`, `dhcp-requested-address`, `agent.*` and `associated-ip`
  are accepted in leg 3. A refusal rule for options that are sent but
  harmful or pointless is a candidate for leg 5.
