# Leg 5b: semantic analysis — design notes

Status: **approved by Dan**, 2026-11-20. Branch `leg/5b-semantics`.
Implements §5.3 and the core checks of §5.7 of the architecture
([2026-11-19-mooring-design.md](2026-11-19-mooring-design.md)) over the
leg-5a model. The task plan is
[docs/plans/leg-05b-semantics.md](../plans/leg-05b-semantics.md).

The markers are the same as in earlier documents: **(Dan)** and
**(Claude's call)**.

## 1. Scope

Package `internal/conf/semantic`, which works over `model.Model`:

- **Scope chains and membership.** For every host and pool: which subnet,
  shared network, groups and pool apply. A host is placed by its
  `fixed-address`, as dhcpd does: it searches the subnets for that address, and
  where the host block is declared does not decide it. Classes that may apply
  are reported as conditional.
- **Inheritance.** The effective value of every parameter and option for a host
  or pool, following dhcpd's evaluation order in `ack_lease`, in this order:
  1. the subnet's group chain up to the global scope;
  2. the pool's chain up to the shared network;
  3. class scopes, last matched first;
  4. the host's group chain.

  Later scopes override earlier ones (`server/dhcp.c` :2255–2271, :2478).
  The statement operators follow `common/options.c` `set_option`:
  - `option` and `supersede` replace;
  - `default` sets the value only if nothing has set it;
  - `prepend` and `append` combine.

  Values set inside `if`, `switch`, `on` or a class scope are reported as
  **conditional** (architecture §5.5a). Every rule cites its source line and
  has a unit test.
- **References.** Each of these must resolve: a zone → its key; a pool's
  `failover peer` → the peer; `allow` / `deny members of "c"`, `subclass` and
  `add` → the class; a host's `group "name"` → the group. dhcpd resolves these
  while parsing, so a missing one makes it refuse the file.
- **Containment.**
  - The subnet number and netmask must be consistent.
  - Ranges and pools must lie inside their subnet.
  - C1: every host's `fixed-address` lies in a declared subnet.
  - C8: subnets do not overlap.
  - C3: pools do not overlap each other.
- **Uniqueness and identity.**
  - C4: host names, fixed addresses and client IDs are unique. A MAC address
    is unique among hosts that have no client ID (R10).
  - C5: every host has a hardware address, a client ID or a host-identifier.
- **Context rule C6.** When DDNS is on, every subnet holding reservations has a
  forward and a reverse zone. The reverse zone is matched by the subnet's
  `in-addr.arpa.` name and the forward zone by the effective `ddns-domainname`
  or `domain-name`.
- **The items that legs 2–4 left for this leg:**
  - `lease-id-format` and `db-time-format` outside the global scope (they act on
    the whole file);
  - contradictory pairs in one scope (`authoritative; not authoritative;`,
    `allow X; deny X;`): the later one wins, so the earlier one has no effect;
  - parameters that have no effect in a host, placed in a group that holds only
    hosts;
  - `authoritative` in a group that declares no subnet after it;
  - options that are sent to clients but are harmful or pointless (question 1
    below).

**Findings.** Each finding has a stable `ID` made of the check and the subject,
so leg 6 can apply checks relative to the baseline (R24), plus a `Path` from
`model.CommentAnchors`. There are two severities, **error** (blocking) and
**warning** (shown, but does not block, architecture §7). Findings never contain
source text or the secret.

**Accepted when** (architecture §13):
- the inheritance tests cite their sources;
- the core checks run on the ns10 fixture, and their findings are listed for
  Dan;
- the corpus agrees with dhcpd for every reference and containment refusal that
  dhcpd itself makes at parse time.

## 2. Open for Dan

1. ~~Harmful-but-sent options~~ **Decided (Dan, 2026-11-20): accept, with
   explicit warnings.** `dhcp-option-overload`, `dhcp-requested-address`,
   `associated-ip` and `agent.*` never block. Each gets a **warning** finding
   (`S-harmful-option`) whose fixed message says what dhcpd will actually do,
   from the source:
   - `dhcp-option-overload`: sent only to clients that send no request list. It
     is not removed when dhcpd adds its own (`common/options.c:656-790`,
     `:833-840`), and without real overloading it makes the client decode the
     boot filename and server name as options.
   - `dhcp-requested-address` and `associated-ip`: sent in every reply, where
     they mean nothing (`common/options.c:669-670`).
   - `agent.*`: when any agent sub-option is configured, dhcpd does **not**
     echo the relay's option 82 at all; only the configured sub-options are sent
     (`server/dhcp.c:5643-5654`, no merging). Corrected 2026-11-20 from an
     earlier wording ("replaces the relay's own sub-option") that understated it.

   Leg 6 writes warning findings to the structured log **at the warning log
   level** (and returns them in API responses), so they appear whenever the
   configured log level includes warnings.
2. **C6 — decided (Dan, 2026-11-20): an error, applied relative to the existing file.** This is a
   deliberate departure from dhcpd, which silently skips a DNS update when no
   declared zone matches. It still hands out the lease
   (`common/dns.c:2554`, `:2792`; DNS zone lookup is "not yet implemented",
   `:2556-2570`). When DDNS is on, every subnet holding reservations must have
   a declared forward zone (matching each host's name built from
   `ddns-hostname` / host name plus the effective `ddns-domainname` or
   `domain-name`) and its `in-addr.arpa.` reverse zone.
   - A change that **introduces** the gap is refused, and the draft is
     unchanged. A batch can add a reservation and its zones together.
   - A gap that **already exists** (e.g. after reconciling a hand edit) is
     reported as an **error** on every draft view and diff and logged at error
     level. It blocks no unrelated change and no deployment (R24).
   - Either zone missing is an error (Dan). Whether the DNS server actually
     accepts the updates is checked at run time from dhcpd's log, in leg 8 (Dan).
   - ns10 passes today: reservations exist only in 192.168.30.0/24 and
     192.168.40.0/24, which both have both zones.
3. **R10 — decided (Dan, 2026-11-20): scope by shared network.** dhcpd chains
   hosts of one MAC or client ID (server/mdb.c:283-307). For a fixed address
   it takes the first host in the chain with an address on the client's shared
   network (server/mdb.c:735-778 find_host_for_network). For a dynamic lease
   it takes the first host with no fixed-address (server/dhcp.c:2435-2470).
   - Chain model (ruling 12). Hardware and client-ID chains share one
     n_ipaddr list (server/mdb.c:283-307, :303-305). A host appended to an
     existing hardware list is not linked into an existing client-ID list
     (np != NULL, :367-374). Lookups walk the list in declaration order. For a
     fixed address dhcpd looks up the client ID first and keeps that host even
     when it has no address on the client's network, then skips the MAC
     lookup (server/dhcp.c:4252-4275). For a dynamic lease it takes the first
     host with no fixed-address in the ID list, else in the MAC list
     (dhcp.c:2419-2470).
   - S-dup-mac / S-dup-client-id (error): a later host shares the identity
     with an earlier one, and either both have fixed addresses on one shared
     network or both have no fixed-address. For S-dup-mac the earlier host
     may also have a client ID. The later host is then never used there. A
     subnet outside any shared network is its own. Hosts on different shared
     networks, and a fixed/dynamic pair, are accepted. A host whose
     fixed-address lies in no subnet is left to S-host-outside /
     S-host-unresolved.
   - S-dup-client-id (warning): the host's MAC and client ID are both already
     used, by different earlier hosts, so it is not in its ID's list. A client
     sending the ID matches the earlier host, never this one. It is still
     used for clients that send no ID.
   - S-id-shadow (warning): a MAC-only host B has a host A that either has
     B's MAC and is declared after B, or (anywhere in the file) has a type-1
     ID (0x01 + MAC) that embeds it. A has no fixed
     address on B's network. A client that sends A's ID there gets no
     reservation. A warning, because whether the client sends that ID can't
     be known statically. The split layout (B and A both fixed on one
     network, as ns10 has) and an A with B's MAC declared before B (S-dup-mac) give
     no S-id-shadow.

## 3. Results (built 2026-11-20)

**Evaluation order** (cited from dhcpd): subnet chain, then pool, then
classes, then host. Classes are applied first-matched last, so the first
match wins; a subclass takes its parent class's slot. On commit, only the last
executed body applies. The pool's chain is the pool itself.

**What import refuses.** Only conditions dhcpd itself refuses at parse or
start time: S-ref-key, S-ref-peer, S-ref-class, S-ref-group, S-subnet-mask,
S-range-outside, S-pool-overlap, S-dup-host-name, S-ref-group-dup (a host
naming a group declared twice before it: "unknown group", dhcpd -t refuses,
Ruling 10). Everything else is reported
in `ImportReport.Semantic` for leg 6 (baseline-relative blocking, R24).
`FromFile` errors with `ErrNoSemantic` if the semantic Analyzer is not linked.

**Silent failures now closed** (Dan's principle):
- C1; C5; C8.
- C4: duplicate fixed-address; client ID compared by raw bytes; MAC compared
  among hosts without a client ID, both scoped by shared network (R10, §2.3);
  case-only duplicate host names (same DNS name).
- S-id-shadow (warning) and the S-dup-client-id chain warning (§2.3).
- C6: either zone missing; no domain. DDNS counts as on only when the
  global `ddns-update-style` is set and not none (dhcpd reads it from the
  global scope at startup, server/dhcpd.c:1250-1261), and a reserved host
  counts only when its effective `update-static-leases` is true (static
  leases skip the DNS update otherwise, server/ddns.c:234-245).
- Global-only `lease-id-format` / `db-time-format`.
- Contradictions (`authoritative` only when no subnet lies between).
- group-hosts-noeffect.
- `authoritative` placement: Error when it has no effect, Warning when partial;
  per-subnet toggles are not flagged.
- A subnet inside a group inside a shared network.
- Duplicate group names: a warning (the second declaration deletes the
  first; earlier hosts keep their group, and a later host naming it is
  refused as S-ref-group-dup, so nothing fails silently).
- Harmful-but-sent options (warnings); `agent.*` suppresses the relay's whole
  option 82.

**dhcpd facts found.** Key names are case-insensitive (ASCII fold only,
omapip/hash.c casecmp); class, group and peer names are case-sensitive.
Duplicate-group semantics: common/memory.c:58-61, :74-118.

**Corpus.** `sem:` corpus of 54 fixtures, all agreeing with real dhcpd under
the rules.

**ns10.** Analyze findings by check ID: anonymised fixture none; the raw live
file (counts and IDs only, run locally by `TestLiveSemantic`) none.

## 4. Notes for later legs

- Leg 6 imports package `semantic` explicitly in its own packages (the
  Analyzer registers itself on import).
- Blocking is baseline-relative, keyed by `Finding.ID`.
- `Value` holds a single candidate (the fallback is lost); API views should say
  "conditional".
- `Effective` keys carry a `dhcp.` prefix while equiv paths do not; one mapping
  is needed.
- Finding IDs are anchored for stability: each is the check plus the subject
  key, built from the nearest named ancestor (Global, named group, subnet,
  shared network, class, zone, key, failover peer) and the subject's segment
  with an ordinal counted among that segment's items anywhere below the
  anchor; anonymous groups, pools, ranges, ifs and the like are skipped. A
  host is keyed by its name alone (`S-dup-mac:Host(b)`) and a subclass by
  class and data (`Subclass(c 01:00:...)`), so moving them between groups
  keeps the ID. The remaining ordinal (e.g. `Global/Subnet(...)#0/Range#1`)
  shifts only when an item of the same segment is inserted earlier under the
  same anchor. `Path` is still the full display path.

## 5. Approved by Dan (2026-11-20)

Leg 5b and the rulings made during the build were approved, including R10
scoped by shared network (Dan) and S-id-shadow as a warning. The same
fixed-address on two hosts with different MACs stays an error.
