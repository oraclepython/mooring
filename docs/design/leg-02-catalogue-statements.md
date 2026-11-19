# Leg 2: statement catalogue, placement, argument grammar — design notes

Status: **built, awaiting Dan's review**, 2026-11-19. Branch
`leg/2-catalogue-statements`. Implements §5.2 and §5.6 of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)) for
declarations and parameters. The task plan is
[docs/plans/leg-02-catalogue-statements.md](../plans/leg-02-catalogue-statements.md).

The markers are the same as in the earlier documents: **(Dan)** marks Dan's
decisions and **(Claude's call)** marks proposals Dan has not ruled on.

## 1. Scope

In:

- `internal/conf/catalogue`: one table describing every declaration and
  parameter of dhcpd.conf(5). Each entry says where the statement may appear,
  where it is accepted but has no effect, its argument grammar, whether it
  can repeat, what it means, and the source it was taken from.
- A checker over the leg-1 CST that applies the table to a whole file:
  unknown statements, placement, no-effect placement, argument grammar and
  repetition. This is check L2 of the architecture (§7), run on file text;
  leg 6 runs the same table while decoding API requests.
- A `dhcpd -t` harness on the real 4.4.3-P1 image, and a **corpus**: one
  generated fixture per catalogue entry and scope, with dhcpd's verdicts
  stored in a golden file.
- Moving `Pos` and `Error` out of `lexer` into a neutral package (leg-1 notes
  §9).

Out (later legs): `option …` statements and option definitions (leg 3).
Expressions and the bodies of `if` / `elsif` / `else`, `on …` and `switch`,
plus `set`, `unset`, `eval`, `log`, `execute`, `return` and `class` `match`
expressions (leg 4). The catalogue lists these keywords as **deferred**, so
the checker neither refuses them nor checks their contents. Typed model and
semantics come in leg 5.

**Accepted when** (architecture §13): every statement × scope fixture agrees
with dhcpd wherever dhcpd rejects, and every "accepted but no effect" entry
cites its source.

## 2. Where dhcpd's rules live (findings, 2026-11-19)

All references are to ISC-DHCP 4.4.3-P1 (`dhcp-4.4.3-P1.tar.gz`, sha256
`0ac416bb…3c7`), which is the version on ns10.

1. **Declarations and structural statements** are handled in
   `server/confpars.c` `parse_statement` (line 356). It has explicit scope
   checks: `host` not in host/class; `shared-network` not in
   shared-network/host/subnet/class; `subnet` not in host/subnet/class;
   `pool` only in subnet or shared-network, never nested; `range` only in a
   subnet; `failover peer` only global or in a shared-network;
   `authoritative` not in a host; and others. Each check calls `parse_warn`,
   which makes `dhcpd -t` fail.
2. **Parameters** (`default-lease-time`, `ddns-*`, `authoritative`,
   `log-facility`, …) are the 103 entries of the *server option space*
   (`server/stables.c`, `server_options[]`). Each has a format string (`f`
   flag, `T` lease time, `t` text, `I` address, `L`/`S`/`B` unsigned
   integers, `N<enum>.` enumeration, `6` IPv6, `X`, `U`, `k`). They are
   parsed by `common/parse.c` `parse_executable_statement` (fallback at line
   ~2715) **in any scope**. dhcpd never rejects their placement.
3. **Whether a parameter has effect** depends on where dhcpd reads it. Some
   are read once at startup from the global scope (`server/dhcpd.c`, for
   example `ddns-update-style` at :1250 and `log-facility` at :1322). Others
   are evaluated per lease through the whole scope chain (`server/dhcp.c`,
   for example `default-lease-time` at :2658). A startup-only parameter
   placed in a subnet is accepted by dhcpd and **silently ignored**, which
   is anti-goal 1. The catalogue derives its "no effect" scopes from these
   lookup sites, citing each one.
4. **Unknown keywords** fall through to an *eval statement*
   (`common/parse.c` ~2730–2750). The line is parsed as an expression,
   evaluated and thrown away. **This is what ns10's `ddns-txt = "…";` lines
   are**: `ddns-txt` is not a dhcpd keyword (it appears only as a tag name in
   `server/ddns.c:39`), so each line compares an unset variable with a
   string and does nothing. All 34 of them in ns10's file have no effect
   (§7, question 1).

## 3. Catalogue model (Claude's call)

```
Scope        bitset: Global, SharedNetwork, Subnet, Pool, Group, Host, Class,
             Subclass, Key, Zone, FailoverPeer
Entry        Keyword       "default-lease-time", "allow unknown-clients", "failover peer", "hardware"
             Kind          Declaration | Parameter | Permit | Substatement | Deferred
             Allowed       scopes where dhcpd accepts it and it has effect
             NoEffect      scopes where dhcpd accepts it but ignores it → Mooring refuses
             Unsupported   non-empty reason → refused everywhere (DHCPv6, LDAP: architecture non-goals)
             Args          argument grammar (§4)
             Repeatable    may appear more than once in one scope (`allow …` forms may; most may not)
             Inherited     nested scopes inherit it (meaning only; used from leg 5)
             Meaning       one line
             Source        "server/stables.c:217; server/dhcpd.c:1250"
             Sample        a valid argument text, used by the corpus generator
```

Every scope outside `Allowed | NoEffect` is one where dhcpd rejects the
statement. Lookup is by the longest keyword prefix of the statement's words,
so `not authoritative`, `allow unknown-clients`, `failover peer` and
`hardware` each find their own entry.

The scope of a block comes from its header: `shared-network`, `subnet`,
`pool`, `group`, `host`, `class`, `subclass`, `key`, `zone`,
`failover peer`. A block headed `if`, `elsif`, `else`, `on` or `switch`
is a deferred context, so the checker skips its body until leg 4.

`include` stays a global statement. Refusing it is the importer's job (leg 6),
as already decided.

**Non-goals are explicit entries (Claude's call):** DHCPv6 statements
(`subnet6`, `range6`, `prefix6`, `pool6`, `fixed-address6`, `dhcpv6-*`,
`preferred-lifetime`, …) and the 21 `ldap-*` parameters are catalogued with
an `Unsupported` reason. They are refused with a clear message, never
reported as "unknown".

## 4. Argument grammar (Claude's call)

The checker parses each statement's words against the entry's grammar,
built from small typed parsers. For parameters the grammar follows the
format letter, and the exact accepted forms are taken from
`common/parse.c` (`parse_option_token`, `parse_boolean`,
`parse_ip_addr_or_hostname`, …). Each parser cites the function it mirrors.
Declarations get hand-written grammars:
- `subnet <ip> netmask <ip>`
- `range [dynamic-bootp] <ip> [<ip>]`
- `hardware <type> <mac>`
- `fixed-address <ip-or-host>, …`
- `key <name>` with `algorithm <name>` and `secret <base64>`
- `zone <domain>` with `primary` / `secondary` / `key`
- `failover peer "<name>"` with its own substatement set
- `class "<name>"`
- `subclass "<class>" <data>`

Base64 split by the lexer at `=` is joined again from adjacent tokens (leg-1
notes §2).

Argument errors never quote values: the TSIG secret is an argument.

## 5. Checker and findings (Claude's call)

`catalogue.Check(*cst.File) []Finding`. A Finding has a check ID, a
position, the entry keyword (from the catalogue, never source text), the
scope and a fixed message. The check IDs are:

| ID | Meaning |
| --- | --- |
| `L2-unknown` | not a dhcpd statement: dhcpd would treat it as an expression evaluated for nothing, or reject it |
| `L2-placement` | dhcpd rejects it in this scope; the message names the scopes where it *is* allowed (architecture §7) |
| `L2-no-effect` | dhcpd accepts it here but ignores it (anti-goal 1) |
| `L2-unsupported` | a non-goal (DHCPv6, LDAP) |
| `L2-args` | the arguments don't match the grammar |
| `L2-repeat` | a non-repeatable statement appears twice in one scope |

On the ns10 fixture the expected result is exactly 34 `L2-unknown`
findings, one per `ddns-txt` line, and nothing else.

## 6. dhcpd harness and corpus (Claude's call)

- **Image:** `wastrachan/dhcpd@sha256:12f36271…122d4` (`latest` on
  2026-11-19, built 2022-10-17, Alpine `dhcp-server-vanilla-4.4.3_p1-r0`).
  ns10 runs the same digest (confirmed by Dan, §7).
- **Harness:** `internal/conf/dhcpdtest`. It runs one container per batch
  (`--network none`, `--read-only`, fixtures mounted read-only) and loops
  `dhcpd -t -4 -q -cf` over every file, recording each exit code. It
  honours `DOCKER_CONTEXT` (this laptop needs `default`) and never talks to
  ns10.
- **Corpus:** fixtures are **generated** from the catalogue, one per entry ×
  scope, each a minimal valid config with the statement (its `Sample`)
  placed in that scope. The fixtures themselves are not committed. dhcpd's
  verdicts are committed as `testdata/corpus/dhcpd-verdicts.golden` (one line
  per fixture: `<keyword>@<scope> accept|reject`).
- **Two tests:**
  - `TestCorpusAgreement` runs everywhere, with no Docker. It compares
    Mooring's verdicts with the golden:
    - dhcpd reject ⇒ Mooring refuses;
    - Mooring refuses where dhcpd accepts ⇒ the entry is `NoEffect` or
      `Unsupported` there, with a source.
  - `TestCorpusAgainstDhcpd` runs only with `MOORING_DHCPD=1`. It runs the
    real dhcpd and compares with the golden (`-update` rewrites it).
- `testdata/conf/features.conf` is corrected so that it passes `dhcpd -t`:
  `option text` is fixed and `include` is removed, because the leg-1 parser
  tests already cover `include`. `ns10-anon.conf` already passes.

## 7. Open for Dan

1. **ns10's 34 `ddns-txt = "…";` lines do nothing** (§2.4). The checker
   reports them as `L2-unknown`, which is correct. How should the import
   (leg 6) treat them? Options:
   - (a) Remove them from ns10 by hand before cut-over.
   - (b) **Recommended:** import accepts them as pre-existing findings
     (baseline-relative, R24), reports them, and does not carry them into
     the model, so the first deployment drops them. That changes the file
     but not dhcpd's behaviour.
   - (c) Carry them through unchanged.

   Not blocking for leg 2. If they were meant to publish TXT records, that
   needs a real mechanism, which would be a separate topic.

   Established facts (ISC 4.4.3-P1): `ddns-txt` is the lease-binding variable
   dhcpd itself writes in interim style (server/ddns.c:912) and reads back
   from the lease (server/ddns.c:325). A config line without `set` is an eval
   statement that stores nothing. ns10 uses `ddns-update-style standard`,
   whose state is `ddns-dhcid` (server/ddns.c:548-550). ns10's forced DNS
   updates come from `update-conflict-detection off` (startup-only, read via
   get_conflict_mask, server/ddns.c:2268, called from server/dhcpd.c:1307)
   and `update-optimization off`.

   **Decision (Dan, 2026-11-19):** test before deciding. A later leg runs
   dhcpd together with a throwaway DNS server in local containers, never
   touching ns10. It registers a reserved host with and without its
   `ddns-txt` line and compares the resulting zone records. The choice
   between (a), (b) and (c) is made on that evidence, before leg 6 settles
   how import treats these lines. Scheduling (Claude's call): the first task
   of leg 6, unless Dan wants it sooner.
2. ~~Image digest~~ **Settled (Dan, 2026-11-19):** ns10 runs
   `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`,
   the same image as the test harness. Dan checked this on ns10 himself.

## 8. Notes for later legs (from the leg 2 build)

- Leg 5: a group holding only hosts makes parameters whose Host scope is
  NoEffect (one-lease-per-client, duplicates, min-secs, boot-unknown-clients)
  ineffective. The L2 checker can't see group contents; semantic analysis
  should.
- Leg 5: `authoritative` in a group applies only to subnets declared after it
  (clone_group, common/memory.c:144).
- Leg 5/6: `dynamic`/`deleted` are refused in groups (dhcpd 4.4.3-P1 rejects
  them as the last statement of a group body, server/confpars.c:3012-3027);
  `static`, `no failover peer` are Unsupported because dhcpd 4.4.3-P1 cannot
  parse them in config.
- Corpus: each entry has one Sample, so scope-specific argument forms
  (failover peer `primary;`/`secondary;`) are covered by unit tests, not
  dhcpd fixtures.
- Argument parsers are stricter than dhcpd on junk (e.g. negative numbers for
  unsigned formats are refused; dhcpd wraps them).
- Leg 5/6: `lease-id-format` and `db-time-format` are accepted in every
  scope but act file-wide at parse time; placing one in a host silently
  changes the whole file. Leg 5 should refuse them outside the global scope.
- Leg 5: contradictory pairs in one scope (`authoritative; not
  authoritative;`, `allow X; deny X;`) pass L2; semantic analysis should flag
  them.
- Leg 3: option checking needs per-file context (user-defined option spaces
  and `option … code …` definitions), so `Check` will need a context
  parameter or a `Checker` type. That change only adds to the API.
- Leg 6: the API decodes one statement into a scope it already knows. Export
  a per-statement check (for example `CheckItem(words, block, scope)`, or a
  `Checker` holding the per-scope repeat state) rather than copying the
  check order. `Grammar` works on lexed tokens (`Base64` relies on token
  adjacency), so the API must lex the statement text, not build tokens by
  hand.
- Housekeeping: `BlockScope` keeps its own header→scope map separate from
  the catalogue, so a new block type means editing two places. The
  `SetTestTable` hook swaps the global registry, so catalogue tests must not
  use `t.Parallel()`.
