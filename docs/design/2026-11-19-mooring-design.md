# Mooring: design

Status: **approved by Dan, 2026-11-19** (leg 0). Branch `design/architecture`.
"Mooring" is a working name (alternatives kept open: Lessor, Leash, Dibs,
Quartermaster).

Mooring replaces `dhcpres` (github.com/oraclepython/dhcpres, Python). The
dhcpres design, plan, build ledger and rulings R1–R28 live in
`internal-network` on branch `36-dhcp-reservation-script`
(`network-redesign/dhcp-reservation-script*.md`). "dhcpres §n" below refers to
that design; "Rn" to its rulings. Where this document is silent, dhcpres
behaviour is the reference.

Decisions are marked **(Dan)** when Dan made them in the 2026-11-19 design
session, and **(Claude's call)** when Claude proposed them and Dan did not
object or rule on them. Unmarked text follows from those.

## 1. Intent

dhcpres works, but using it needs uv, Python, the dhcpres codebase and root
SSH to ns10 on whatever machine Dan is at. That is neither standard nor simple
(Dan). Mooring moves the work onto ns10 behind a REST API, so any HTTP client
can manage the DHCP configuration, and the laptop needs at most one static
binary.

The API is the source of truth for `dhcpd.conf` at all times, except at the
very first deployment, when it reads the live file once (Dan). Every change
arrives as a CRUD request on the region of the file it belongs to (global
settings, subnets, pools, reservations, …), passes value validation and a
**grammar validation layer that understands the dhcpd.conf language
semantically**: what each statement and declaration block is for, where it may
appear, and what it means in the context of the whole file (Dan). It is
impossible to put a statement in a region where it does not belong, for
example `authoritative` inside a host block (Dan).

Mooring is **target-agnostic**: usable by other individuals and companies
for their own ISC-DHCP servers, not only for ns10 (Dan). ns10 is the first
deployment, and its house rules (VLAN ranges, reservation pairs) are a site
profile on top of a generic core (§5.7).

### Goals

- G1. A REST API on ns10 that is the single source of truth for the whole of
  `dhcpd.conf` (Dan).
- G2. Dedicated endpoints per region of the file; a request can only express
  what that region allows (Dan).
- G3. Four validation layers: values, grammar/placement, whole-model
  semantics, `dhcpd -t` (§7). Values and grammar from Dan; the split into four
  is Claude's call.
- G4. A semantic parser for the **full** ISC-DHCP 4.4 `dhcpd.conf` grammar:
  every declaration block (global, shared-network, subnet, pool, group, host,
  class, subclass, key, zone, failover peer, …), every statement in the
  catalogue, and the expression language with conditional and event blocks
  (dhcp-eval(5)), each parsed into a typed tree and checked (Dan: "each and
  every declaration block"; option C).
- G4a. **Every region is writable through the API**, including
  shared-network, group, class, subclass, failover peer, and `if`/`elsif`/
  `else` and `on commit|release|expiry` blocks inside every scope that allows
  them (Dan: option C, target-agnostic).
- G4b. Target-agnostic: nothing ns10-specific in the core; site rules are
  an optional profile (§5.7); container, path and log-marker names are
  configuration (Dan's goal; the split is Claude's call).
- G9. **Every Mooring component runs as a Docker container**; nothing is
  installed on the host itself (Dan).
- G5. One-time import of the live file, proven lossless by regeneration
  (dhcpres §6.1 carried over).
- G6. Changes are staged in a draft and go live only through an explicit
  deployment that tests, backs up, installs, restarts and verifies; rollback
  to any earlier deployment (Dan: option B).
- G7. A laptop client `moor`: one static binary per OS, no runtime
  dependencies (Claude's call, follows from G1 and the intent).
- G8. Plain REST/JSON, so curl and Postman work without `moor`.

### Non-goals (v1)

- DHCPv6 (`dhcpd -6`, `subnet6`, …). The catalogue is IPv4 only.
- ISC-DHCP versions other than 4.4.x (4.4.3-P1 is the final release and the
  reference).
- `include` files: an import refuses a file that uses them (as dhcpres).
- Editing `dhcpd.leases`. Reading it for warnings is in scope (dhcpres §7.4).
- Editing AdGuard, Uptime Kuma or Technitium (ns10 profile effects may
  mention them).
- One API instance managing several DHCP servers. Each server runs its own
  instance.
- dhcpd not running in Docker (installed as a host service). v1 manages
  dhcpd in a Docker container only; a host-service target is a later
  feature (follows from G9, Claude's call).
- ~~A web UI.~~ In scope since 2026-12-03 (Dan): see
  `2026-12-03-frontend-design.md`, which amends §4, §8.1, §10 and §13.
- Multi-user accounts and roles. One bearer token for now (Dan).
- Moving to Kea (considered and rejected by Dan, §3).

### Principle: close dhcpd's silent failures (Dan, 2026-11-20)

Where dhcpd fails silently (accepts a configuration but quietly does not do
what it says, or drops something at run time without an error), Mooring covers
that gap through its workflows. It either **prevents** the failure: refusing the
change, or warning where Dan has ruled the case is legitimate. Or it **detects
and reports** it: for example, DDNS update failures read from dhcpd's log
after a deployment (leg 8). Examples so far: no-effect statements and options
(legs 2–4), C6 missing DDNS zones (leg 5b), harmful-but-sent options
(warnings, leg 5b).

### Anti-goals (failure even if it works)

- A statement ends up in a region where dhcpd would reject it or silently
  ignore it, because the API accepted it.
- The first generated file differs in meaning from the live file.
- A deployment installs anything other than the exact rendered text that was
  shown and tested.
- dhcpd is left stopped or running a broken config after a failed deployment.
- Mooring overwrites a `dhcpd.conf` someone edited by hand on ns10.
- The API container can do more on ns10 than write the config folder and
  ask the helper to test a config or restart dhcpd; the helper container can
  be made to do anything beyond its three commands.
- The TSIG secret or an API token appears in git, issues, PRs, logs, API
  responses or error messages (repo CLAUDE.md).

## 2. Constraints

| Constraint | Source |
| --- | --- |
| Stay on ISC-DHCP (4.4.3-P1 on ns10) | Dan |
| Target-agnostic: no ns10 names, paths or rules in the core; all of them in configuration or the ns10 site profile | Dan |
| First target ns10: stock `wastrachan/dhcpd` container `isc-dhcpd`, host network, config `/dockerdata/data/isc-dhcp/config/dhcpd.conf` (= `/config/dhcpd.conf` in the container), compose in `/dockerdata/data/isc-dhcp/`, files owned by 1000:1000 | dhcpres §2; checked 2026-11-19 |
| Work in legs (§13): each leg on its own branch, reviewed and approved by Dan before the next starts | Dan |
| Go for every component | Dan |
| The API runs in its **own container** next to `isc-dhcpd`, sharing the config folder | Dan |
| dhcpd is restarted only through a small **restart helper** (§9) | Dan |
| Every Mooring component (API, helper) runs as a Docker container; nothing standalone on the host | Dan |
| Auth: one bearer token for now | Dan |
| Storage: SQLite through `modernc.org/sqlite` (pure Go, no cgo); the model stored as a JSON document per revision (§6) | Dan |
| Data access through the `ent` ORM behind `internal/store`; replication, if ever built, is an application-layer protocol, not a database feature (§6.4) | Dan, 2026-11-20 |
| Build order: parser first (§13) | Dan |
| Code in `github.com/oraclepython/mooring` (private); all new work on a dedicated topic branch | Dan |
| VLAN layout, DDNS on, pair convention, comment rules: as in dhcpres §2, §5.5, §5.8 | Dan (#34, #36) |
| No secrets in git, issues, PRs or output | repo CLAUDE.md |
| ISC DHCP has been end-of-maintenance since 2022: the grammar is frozen | ISC |

## 3. Approaches considered

**Overall: REST service vs keep dhcpres vs Kea.** Keeping the laptop CLI
leaves the dependency problem. Kea (ISC's successor) ships a REST control API
and a JSON config, but means a server migration (DDNS/TSIG, all
reservations, the custom checks) instead of a tool. **REST service in front of
ISC-DHCP (Dan).**

**When a change goes live.**

| Approach | Verdict |
| --- | --- |
| A. Every CRUD call deploys at once | Rejected: a restart per edit, no review, multi-step changes go live half done |
| **B. Draft, then explicit deployment** | **Chosen (Dan).** dhcpres plan → apply in REST form; batches restarts |
| C. B plus a "deploy now" flag on single changes | Rejected for the API; the convenience lives in `moor --deploy` with a confirm prompt (Claude's call) |

**Language.** Go vs Rust vs C#/Java. Rust models the grammar most tightly
(enums with data, exhaustive `match`) but costs a slower edit loop and a
steeper start; C#/Java need a runtime on the laptop. **Go (Dan):** one static
binary per component, standard library HTTP/JSON, a pure-Go SQLite, fast
builds.

**Where the API runs.** Inside the `isc-dhcpd` container (custom image; a bad
dhcpd restart takes the API down) vs **its own container plus a restart
helper (Dan)**. Docker socket in the API container was rejected: root-equivalent
on ns10. The helper itself is a container too (Dan: no standalone host
components); a host systemd unit was the first proposal and is dropped.
Within containers (Claude's calls): a separate **helper container holding the
Docker socket**, reached by the API over a Unix socket, is chosen; a Docker
socket proxy (e.g. tecnativa/docker-socket-proxy) was rejected because it
filters by API section, so allowing `exec` allows any command in any
container; sharing dhcpd's PID namespace and signalling it was rejected as
dependent on the dhcpd image's entrypoint and blind to the logs needed to
verify a restart.

**Storage.**

| Approach | Verdict |
| --- | --- |
| A. SQLite, a table per block type (as dhcpres) | Rejected: the full grammar nests freely (groups in groups, hosts in groups in shared-networks); mapping that tree to tables is the most error-prone code and every grammar addition needs a migration |
| B. One JSON file, history as numbered files | Rejected: hand-built transactions, history and versioning |
| **C. SQLite holding the model as a versioned JSON(B) document per revision, plus relational tables for drafts, deployments, audit** | **Chosen (Dan).** Tree stored as it is; SQLite transactions and history |
| Embedded document databases (CloverDB, tiedot, chai, BuntDB, bbolt/Badger/Pebble) | Rejected (2026-11-19 survey): stalled, pre-1.0, in-memory, or JSON-unaware; non-Go engines need cgo |

Driver: **`modernc.org/sqlite` (Dan)** over `ncruces/go-sqlite3`.

**Build order.** **A. parser first (Dan)** vs B. one region end to end
(rework the parser as the grammar widens) vs C. port the Python module by
module (copies the free-text statement model; the semantic layer gets bolted
on).

**Auth.** **Bearer token (Dan)** vs mutual TLS vs network allowlist. mTLS can
be added later without changing endpoints.

## 4. Architecture

```
 laptop / any HTTP client                ns10 host
 ┌──────────────┐  HTTPS + bearer token  ┌─────────────────────────────────────────────────┐
 │ moor (Go)    │───────────────────────►│ mooring-api container                           │
 │ curl/Postman │                        │  api ─► drafts/deploy ─► model ◄─► store        │
 └──────────────┘                        │            │              ▲    (SQLite, data   │
                                         │            ▼              │     volume)        │
                                         │         renderer       parser/semantic         │
                                         │            │ writes                             │
                                         │            ▼                                    │
                                         │  /dockerdata/data/isc-dhcp/config  (shared) ◄───┼── isc-dhcpd container (stock)
                                         │            │ "test" / "restart" / "wait-ready"  │
                                         │            ▼  /run/mooring/helper.sock          │
                                         │  mooring-helper container ─► docker.sock ───────┼──►
                                         └─────────────────────────────────────────────────┘
```

| Component | Responsibility |
| --- | --- |
| `conf` packages (lexer, parser, ast, catalogue, semantic, render, equiv) | The dhcpd.conf language: text ↔ tree ↔ typed model; placement, inheritance, references; deterministic rendering; semantic diff (§5) |
| Model | The typed, region-shaped configuration (§5.4) plus metadata not in the file (comments, zone links; profile metadata such as ns10's ranges and twins, §5.7) |
| Store | Revisions, drafts, deployments, audit, schema version (§6) |
| API | HTTP handlers per region; decoding into region types; error format (§8) |
| Validation | Layers L1–L4 (§7) |
| Deploy | Draft → test → backup → install → restart → verify → record; rollback (§9) |
| `mooring-helper` | Container with the Docker socket: `dhcpd -t`, restart, wait for start; nothing else (§9.2) |
| `moor` | Laptop client (§10) |

## 5. The dhcpd.conf language layer

This is the core of Mooring and is built first (§13). It must understand the
file the way dhcpd does.

### 5.1 Lexer and concrete syntax tree

A hand-written lexer and recursive-descent parser (Claude's call; dhcpd's own
`confpars.c` is hand-written, and dhcpd.conf has irregular corners that
generators handle badly). It produces a **concrete syntax tree** that keeps
every token's position, every comment and the blank-line structure, because
comments are first-class (dhcpres §5.8) and drift reports need positions.

Lexical rules as dhcpres §5.7: statements end at `;`, blocks are a header up
to `{` and a body up to the matching `}`, strings are double-quoted with
backslash escapes, `#` comments run to end of line outside strings,
whitespace is insignificant. Additionally the lexer must handle what the full
grammar needs and ns10 does not use today: data expressions and `if` /
`elsif` / `else` (dhcp-eval(5)), `on commit|release|expiry { … }`, colon
hex strings, `include` (refused at import in v1, as dhcpres).

### 5.2 Statement catalogue

One table, keyed by keyword (and option name for `option`), that is the single
description of the language used by the parser, the validators, the API
decoder and the renderer. Per entry:

- **kind**: declaration block, parameter, option, data-definition (`option …
  code … = …`), event/conditional block;
- **allowed scopes**: the set of block kinds it may appear in (global,
  shared-network, subnet, pool, group, host, class, subclass, key, zone,
  failover peer, …), and where it may appear but has **no effect** (dhcpd
  accepts it silently; Mooring refuses it, anti-goal 1);
- **argument grammar**: typed arguments (IPv4 address, list, quoted string,
  boolean flag `on|off`, integer with range, duration, MAC, client ID, enum,
  expression);
- **meaning**: one line of what it does, inheritance behaviour (inherited by
  nested scopes or not), and whether it can repeat in one scope (`allow` can;
  most cannot);
- **source**: where the entry was taken from (§5.6).

Options (`option <name> …`) get the same treatment from dhcp-options(5), with
their wire types; custom options declared with `option <name> code <n> =
<type>;` (OptionDefinition, R11) extend the option catalogue at runtime.

### 5.3 Semantic analysis

Over the whole tree, after parsing:

- **Scope resolution and placement**: every statement checked against its
  catalogue entry's allowed scopes.
- **Inheritance**: effective value of every parameter and option for every
  host and pool, following dhcpd's scope order (host → group(s) → class →
  pool → subnet → shared-network → global; dhcpres §5.3 is the subset in use
  today). The precise rules are taken from the 4.4.3-P1 source (the order in
  which `server/dhcp.c` evaluates scopes into the option state), each rule
  citing its source location, and pinned by unit tests. `dhcpd -t` cannot
  verify inheritance (it only parses); a harness sending real DHCP requests
  is not part of v1 (Claude's call).
- **References**: zones name existing keys; failover peers named by pools
  exist; classes named by `allow members of` / `deny members of` exist;
  subclasses name existing classes; custom options are defined before use (R11).
- **Containment**: subnet addresses inside their network; pools and `range`
  statements inside their subnet; hosts' `fixed-address` inside a declared
  subnet (C1); subnets not overlapping (C8).
- **Context rules**: those that depend on global settings, e.g. DDNS on ⇒
  subnets with reservations have forward and reverse zones (C6).

The output is the typed model (§5.4) plus a list of findings, each with a
check ID, a subject and a position.

### 5.4 Typed model: region types

The model is a tree of Go types, **one type per region**, each with only the
fields and statement types its region allows. Placement errors are therefore
mostly unrepresentable: a `Host` has no field and no statement variant for
`authoritative`, so a JSON request carrying it fails to decode with a precise
error. Statements the catalogue allows in a region but the model does not
give a dedicated field are carried as typed `Statement` values whose keyword
is checked against the catalogue for that region.

The model JSON is also the storage format (§6) and close to the API's request
and response bodies (§8), so there is one shape, versioned (§6.3).

Core metadata that is not in the file: comments with anchors (dhcpres
§5.8), zone links (subnet → forward/reverse zone, needed by C6), timestamps.
Site metadata (ns10: subnet `static_range` / `reservation_range`, twins and
the pair convention, dhcpres §5.2, §5.5) belongs to the profile (§5.7) and is
stored in the same revision document under the profile's name.

### 5.5 Rendering and equivalence

Rendering is deterministic, as dhcpres §6.3: the same model gives a
byte-identical file, in the current style and order; the secret is written
only into the rendered file. Semantic equivalence is dhcpres §6.2 / R24's
`semantic_diff`, comments included, and is what proves the import and what
`GET /draft/diff` shows next to the textual diff.

**Self-check on every render (Dan, 2026-11-19, added during leg 1).** Every
rendered draft is parsed again by Mooring's own parser and turned back into a
model, and the semantic diff against the model it was rendered from must be
empty, before `dhcpd -t` (L4) runs. A mismatch is an internal error: the
draft is not validated or deployed, and the error names the first differing
entity (secret-masked). This catches renderer bugs in Mooring instead of
relying on dhcpd to reject them.

### 5.5a Expressions, conditionals and events (Dan: option C)

The expression language of dhcp-eval(5) is parsed into a **typed tree**:
data (string/binary), numeric and boolean expressions, every function and
operator (`concat`, `substring`, `suffix`, `binary-to-ascii`,
`pick-first-value`, `option`, `config-option`, `exists`, `known`, `static`,
`packet`, `hardware`, `leased-address`, `encode-int`, `extract-int`,
`lcase`/`ucase`, `encapsulate`, `reverse`, `split`, comparison and logical
operators, regex match, DNS update expressions, …). Each function has a
catalogue entry with its argument and result types and its source (§5.6).
Type errors (a string where a boolean is needed) and functions used where
they have no meaning are refused.

Conditional (`if`/`elsif`/`else`) and event (`on commit|release|expiry`)
blocks are scopes in the model: every region type that dhcpd allows them in
holds an ordered list of statements in which a conditional or event block can
appear, with its own nested statements checked against the catalogue for
that context (for example, event blocks allow only a subset of statements).
Their statements take part in placement checks; for inheritance and effects
they are reported as "conditional" (the effective value depends on the
packet) rather than evaluated (Claude's call).

### 5.6 Where the catalogue's knowledge comes from

The manuals (dhcpd.conf(5), dhcp-options(5), dhcp-eval(5)) are not fully
precise about placement, and dhcpd accepts some placements silently.
Authority, in order: (1) `common/parse.c` and `server/confpars.c` of
ISC-DHCP **4.4.3-P1** (the version on ns10), (2) `dhcpd -t` behaviour of that
version, (3) the manuals. Each catalogue entry records its source.

Verification: a **grammar corpus**, one small fixture per catalogue entry and
scope (allowed and disallowed placements), each run through the real
`dhcpd -t` 4.4.3-P1 in a local test container (Claude's call: the same image
version as ns10, run on the laptop or in CI, never against ns10). The corpus
asserts that Mooring's verdict (accept / refuse) agrees with dhcpd's wherever
dhcpd rejects, and that every "accepted but no effect" entry is backed by the
source.

### 5.7 Core and site profiles (Claude's call, follows from target-agnostic)

Checks are split in two:

- **Core** (always on, for every user): placement and argument grammar
  (L2), expression types, references, containment, overlaps, uniqueness,
  inheritance and effects. From dhcpres: C1 (reservation address in a
  declared subnet), C3 (pools do not overlap each other), C4 (uniqueness,
  with R10), C5 (host has a MAC or client ID), C6 (DDNS on ⇒ zones for
  subnets with reservations), C7, C8, C9.
- **Site profile** (optional, chosen in the API's configuration): a named
  set of extra metadata, checks and effects. The **`ns10` profile** carries
  everything specific to Dan's network: subnet `static_range` /
  `reservation_range` and C2 (reservations inside the reservation range, not
  on the gateway; R16), pools not overlapping those ranges (the ns10 part of
  C3), twins and the pair convention with `reservation-pairs` (dhcpres §5.5,
  §8), the DNS-server twin rule and the AdGuard/Technitium effect texts, and
  the free-address grid's range categories (dhcpres §5.6; without a profile
  the grid shows only reserved, pool, free, network and broadcast).

A profile is Go code compiled in and selected by name (Claude's call; a
plug-in mechanism is not v1). Its endpoints (`/v1/profile/…`, e.g.
`reservation-pairs`, ranges) exist only when it is enabled.

## 6. Storage

SQLite file in the API container's data volume, mode 600, through
`modernc.org/sqlite` (Dan). Schema migrations with numbered SQL files
embedded in the binary and a `schema_version` table (Claude's call; goose or
a hand-rolled runner are both fine, builder decides).

### 6.1 Tables

| Table | Holds |
| --- | --- |
| `revisions` | one row per saved model state: `id`, `parent_id`, `model` (JSONB), `model_version`, `rendered_sha256`, `created_at`, `cause` (`import`, `draft`, `deploy`, `reconcile`, `rollback`), `summary` |
| `drafts` | the working draft: base revision, current working revision, the ordered list of changes (each with its request and result) |
| `deployments` | revision deployed, rendered text hash, backup label, start/end time, result (`applied`, `failed`, `restored`), problem lines (secret-masked) |
| `backups` | label, paths in the config folder and in the data volume, revision, created |
| `audit_log` | time, token ID, method, path, outcome, deployment ID; never bodies or secrets |
| `tokens` | token ID, hash, created, last used (one row for now) |
| `schema_version` | the applied migration number |

### 6.2 Drafts and revisions

A draft is a chain of revisions on top of the base (the last deployed
revision). Every accepted CRUD call writes a new working revision in one
transaction. **One draft at a time** (Claude's call: one operator; it removes
dhcpres's held values and supersede rules). Every write must name the draft
revision it was based on (`If-Match` with the revision as ETag); a mismatch is
412 and a missing `If-Match` 428 (leg 6a), so two clients cannot overwrite
each other's changes.

### 6.3 Model versioning

`model_version` is stored with every revision. When the model shape changes,
a Go upgrade function per version converts old documents on read; deployed
revisions are never rewritten in place (Claude's call).

### 6.4 Future direction: clustering (Dan, 2026-11-20; not a planned leg)

If Mooring grows into a full DHCP server, several Mooring nodes may hold the
same data. Replication would be an application-layer protocol between nodes,
not a database feature. Leg 6a keeps that open cheaply: every write goes
through the ent client (one place to capture changes), revision IDs are
UUIDv7 (no collisions between nodes), and revisions are append-only.

## 7. Validation layers

| Layer | When | What | On failure |
| --- | --- | --- | --- |
| **L1 values** | decoding the request | types: IPv4, MAC (canonical form), client ID, hostnames, durations, integer ranges, enums, quoted strings; required fields | 400, field paths and reasons |
| **L2 grammar** | decoding the request | the region type allows the statement; catalogue placement and argument grammar; repeatability | 422, the statement, the region, and where it *is* allowed |
| **L3 semantics** | after applying the change to the draft | §5.3, the core checks and the enabled profile's checks (§5.7), **baseline-relative (R24)**: a failure already present in the base does not block and is reported as pre-existing | 422, findings with check ID and subject; the draft is unchanged |
| **L4 dhcpd -t** | `POST /draft/validate` and at deployment | the rendered draft through `mooring-helper test` (C10); drift check (C11) | 422 / deployment refused |

Effects and warnings (dhcpres §7.4) are computed after L3 and returned with
every accepted change and by `GET /draft`; they never block.

## 8. The API

### 8.1 Conventions (Claude's calls)

- Base path `/v1`. JSON in and out. HTTPS only, self-signed certificate,
  listening on ns10's management address. `Authorization: Bearer <token>`
  on every request except `GET /v1/health`; since 2026-12-03 a session
  cookie is accepted instead (front-end design §4.2).
- Errors as `application/problem+json` (RFC 9457) with an `errors` array of
  `{path, code, message}` and, for L3, `{check, subject, message}`.
- Every response that returns model data carries the revision as `ETag`;
  writes need `If-Match` (§6.2).
- The TSIG secret is write-only: accepted on `key` create/update, never
  returned (shown as `"[REDACTED]"`), never logged.
  `"[REDACTED]"` in a write body is refused with a 400 and never stored;
  omitting the secret on a PATCH keeps it (Dan, 2026-11-20).
- Region resources are addressed by natural keys as in dhcpres: hosts by
  name, subnets by network (`192.168.30.0/24` URL-encoded as
  `192.168.30.0_24`, builder decides the encoding), zones and keys by name,
  pools by subnet plus range.

### 8.2 Resources

Reads (`GET`) return the **draft** view with `?view=deployed` for the
deployed revision. Writes change the draft only.

| Region | Endpoints |
| --- | --- |
| Global parameters and options | `GET/PATCH /v1/global`, `PUT/DELETE /v1/global/options/{name}`, `POST/DELETE /v1/global/statements` |
| Option definitions | `GET/POST /v1/option-definitions`, `GET/PATCH/DELETE …/{name}` |
| Keys | `GET/POST /v1/keys`, `GET/PATCH/DELETE …/{name}` |
| Zones | `GET/POST /v1/zones`, `GET/PATCH/DELETE …/{name}` |
| Subnets | `GET/POST /v1/subnets`, `GET/PATCH/DELETE …/{net}`, options and statements as for global |
| Pools | `GET/POST /v1/subnets/{net}/pools`, `GET/PATCH/DELETE …/{range}`, options and statements |
| Reservations (hosts) | `GET/POST /v1/reservations`, `GET/PATCH/DELETE …/{host}`, options and statements |
| Shared networks | `GET/POST /v1/shared-networks`, `GET/PATCH/DELETE …/{name}`; subnets and pools inside them are addressed through it or by network |
| Groups | `GET/POST /v1/groups`, `GET/PATCH/DELETE …/{id}`; groups nest and hold hosts, subnets, shared networks |
| Classes, subclasses | `GET/POST /v1/classes`, `GET/PATCH/DELETE …/{name}`, `…/{name}/subclasses` |
| Failover peers | `GET/POST /v1/failover-peers`, `GET/PATCH/DELETE …/{name}` |
| Conditionals and events | in every scope that allows them: `GET/POST …/{scope}/blocks`, `GET/PATCH/DELETE …/blocks/{id}`, nested blocks by path; expressions as typed JSON trees with a text form accepted and returned alongside (builder decides the exact shape) |
| Comments | `GET/POST /v1/comments`, `PATCH/DELETE …/{id}` with anchors as dhcpres §5.8 |
| Free addresses | `GET /v1/subnets/{net}/free` (grid; categories from the profile, §5.7) |
| Site profile | `/v1/profile/…` only when a profile is enabled; ns10: `reservation-pairs`, subnet ranges, twins |
| Draft | `GET /v1/draft` (changes, effects, warnings), `GET /v1/draft/diff` (textual and semantic, secret masked), `POST /v1/draft/validate` (L4), `DELETE /v1/draft`, `POST /v1/draft/batch` (§8.4) |
| Deployments | `POST /v1/deployments` (deploys the draft), `GET /v1/deployments[/{id}]`, `POST /v1/deployments/{id}/restore` |
| Revisions | `GET /v1/revisions[/{id}]` |
| Drift | `GET /v1/drift`, `POST /v1/reconcile` (§9.4) |
| Import | `POST /v1/import` (only when the store is empty, §11) |
| Export | `GET /v1/export` (model JSON, secret masked) |
| Health | `GET /v1/health` (no auth; no details) |

An OpenAPI 3.1 description is generated from (or kept next to) the Go types
and served at `/v1/openapi.json` (Claude's call), so Postman and `moor`
can use it.

### 8.3 A simple change (worked example)

```
PATCH /v1/reservations/printer-office      If-Match: "r57"
{ "mac": "aa:bb:cc:dd:ee:ff" }
→ 200  ETag: "r58"  { reservation …, "effects": [], "warnings": [] }

GET /v1/draft/diff
→ 200  -  hardware ethernet 11:22:33:44:55:66;
       +  hardware ethernet aa:bb:cc:dd:ee:ff;

POST /v1/deployments                        If-Match: "r58"
→ 201  { "id": 42, "revision": 58, "backup": "20261119T153000Z", "result": "applied" }
```

A bad MAC or a duplicate fails at the `PATCH` (L1 / L3 C4); nothing is staged.

### 8.4 Batches: several changes, all or nothing (Claude's call)

`POST /v1/draft/batch` takes an ordered list of operations, each naming a
region endpoint, method and body as it would be sent on its own. L1 and L2
run on every operation; the operations are applied in order to a scratch
copy of the draft; L3 runs **once, on the final state**, baseline-relative
(R24). Any failure refuses the whole batch and the draft is unchanged, which
keeps dhcpres's rule that a plan that makes no sense is not attempted (Dan,
#36). Running L3 on the final state lets changes that are briefly invalid in
between, such as swapping the addresses of two hosts, go through. The batch
becomes one draft revision; `If-Match` applies to the batch as a whole. A
batch that targets an entity a previous operation in it deleted, sets a field
twice, or undoes its own earlier operation is refused (dhcpres §7.3).
`moor` change files and pair operations use batches.

## 9. Deployment, restart helper, drift

### 9.1 Deployment

`POST /v1/deployments`, in order (dhcpres §7.5 with SSH replaced by local
file work and the helper):

1. Lock (one deployment at a time; a second gets 409). The draft is not empty
   and `If-Match` equals its current revision.
2. Drift check (C11): the live file's SHA-256 equals the last deployed
   revision's `rendered_sha256`; otherwise 409 with the semantic diff.
3. Render the draft; write it to `.mooring-test-<16 hex>.conf` (mode 600) in
   the config folder; `helper test <name>`; delete the test file whatever the
   result. Failure: 422, nothing changed.
4. Back up: copy the live file to `dhcpd.conf.mooring-<label>` next to it and
   into the data volume; record the backup.
5. Install all or nothing (R23): write a temp file in the config folder with
   the mode of `dhcpd.conf`, `rename` over it. The API runs as the owner of
   the folder and file (§9.3), so ownership is preserved without `chown`.
6. `helper restart`, then `helper wait-ready <restart_wait_s>` (R13, R14).
7. Success: the draft's revision becomes the deployed revision, deployment
   `applied`, draft emptied.
8. Failure at 5–6: restore the backup the same way, restart, wait; deployment
   `failed` (or `restored` if the restore verified); draft kept; problem lines
   from the container log, secret-masked.

### 9.2 `mooring-helper` (Dan's choice; protocol is Claude's call)

A small Go binary in its **own container** (Dan: every component is a
container). It is the **only** Mooring container with the Docker socket
(`/var/run/docker.sock` mounted). It listens on a Unix socket
`/run/mooring/helper.sock` in a named volume shared with the API container,
mode 660, group shared with the API container's user. It has no TCP port
and no network (`network_mode: none`), a read-only root filesystem, no
mounts besides the Docker socket and that volume, and drops all Linux
capabilities. The API container has no Docker socket and no host access.

**Trade-off (stated plainly):** the Docker socket is root-equivalent on the
host, so a compromise of the helper container is a compromise of the host.
The exposure is limited to what can reach its Unix socket (only the API
container) and to its fixed command set below; the helper never interprets
anything beyond these three requests.

It accepts one request per connection, as one JSON line, and answers with one
JSON line `{ok, rc, output}` (output secret-masked):

| Request | Does |
| --- | --- |
| `{"op":"test","name":".mooring-test-<16 hex>.conf"}` | `docker exec <container> dhcpd -t -4 -cf <container_conf_dir>/<name>`; the name must match `^\.mooring-test-[0-9a-f]{16}\.conf$` |
| `{"op":"restart"}` | reads ns10's UTC time, `docker restart <container>`, returns the time (R13) |
| `{"op":"wait-ready","since":"<time>","timeout_s":N}` | polls `docker logs --since <time>` every second for `Server starting service.` up to N s (R14) |
| `{"op":"status"}` | no arguments, no lock: `{ok, rc, output, status:{running, started_at, ready}}` from `docker inspect` (`State.Running`, `State.StartedAt`) and the start marker in the log since then; answers during a restart, bounded by 5 s |

`status` is also served alone on a second socket, `status.sock` (default
`/run/mooring-status/status.sock`, mode 0660, own volume `helper-status`, not
mounted in the API): every other op is refused there with `this socket serves
only status`, so the leases service learns whether dhcpd runs without reaching
the helper's other ops or the Docker socket behind them.

It talks to the Docker Engine API over the socket (no `docker` CLI in the
image). Target container name, its config directory, the start marker
(`Server starting service.`) and timeouts come from the helper's own
configuration (environment or a mounted read-only file), never from
requests. One request at a time; every request is logged as one JSON line to
stdout (op, result, duration). Timeouts as R15.

### 9.3 Container setup

The API container runs as **UID:GID 1000:1000**, the owner of the config
folder (`drwxr-xr-x`), `dhcpd.conf` and `dhcpd.leases` (`-rw-r--r--`) on ns10,
checked 2026-11-19; the dhcpd container is the stock `wastrachan/dhcpd`
image. That lets it create temp files and rename over `dhcpd.conf` without
any change to ns10 and without a file-install op in the helper (Claude's
call). It never writes `dhcpd.leases` (read only, for warnings). The config
folder and the data volume are mounted read-write and `/run/mooring` is
mounted. If the owner ever changes, the container's UID follows it; widening
the helper is the fallback, not the default.

Both containers are defined in a compose file in the repo (`deploy/`), with
a setup README, next to the existing compose in `/dockerdata/data/isc-dhcp/`
on ns10 (builder decides whether to extend that compose file or add a second
one). Images are built from the repo (multi-stage, static binaries on a
minimal base such as distroless or scratch). Nothing is installed on the
host outside Docker (Dan).

### 9.4 Drift and reconcile

A hand edit on ns10 makes the live file differ from the last deployed
revision. Deployments then stop (409); reads keep working and `GET /v1/drift`
shows the semantic diff. `POST /v1/reconcile` imports the live file as a new
deployed revision with cause `reconcile`, matching entities by natural key
(dhcpres §6.4); the draft is rebased onto it if it still applies cleanly and
L3 passes, otherwise discarded with a report (Claude's call).

### 9.5 Restore (Claude's call)

`POST /v1/deployments/{id}/restore` means **return to the state deployment
`{id}` installed**, not "undo `{id}`". It needs an empty draft (409
otherwise, so pending work is never lost silently). It re-renders that
deployment's revision and runs the full deployment pipeline (§9.1: drift
check, test, backup, install, restart, verify), recording a new revision with
cause `rollback` whose parent is the current deployed revision; history is
never rewound. The import revision counts as a deployment and can be
restored. Files from before the cut-over (dhcpres era) cannot be restored
through the API; the dhcpres archive and the `dhcpd.conf.dhcpres-<label>`
copies on ns10 cover them. If drift blocks a restore, `reconcile` first; a
deliberate overwrite of a hand edit is a later feature, not v1 (dhcpres's
`rollback` could do it; Mooring keeps the anti-goal strict).

## 10. The laptop client `moor` (Claude's call throughout)

*2026-12-03 (Dan): the web front end is leg 10 (10a–10d, front-end design
§6); `moor` moves to a later leg on the same API.*

One static Go binary per OS (Linux, macOS, Windows), built from the same
repo and sharing the API's request/response types. Config in
`~/.config/mooring/config.toml` (API URL, CA/fingerprint of the self-signed
certificate) and the token in a separate file with mode 600, or the
`MOORING_TOKEN` environment variable.

Commands mirror dhcpres where they still make sense: `moor show <region>
[name]`, `moor free <subnet>`, `moor set|add|delete …`, `moor draft`,
`moor diff`, `moor deploy` (shows the diff, asks y/N), `moor deployments`,
`moor rollback <id>`, `moor drift`, `moor reconcile`, and `--deploy` on a
single change (change, diff, confirm, deploy). Change files (TOML, dhcpres
§7.2) are sent as one batch (§8.4): all of it lands in the draft or none of it.

## 11. First deployment and cut-over

1. Install `mooring-helper` and the API container on ns10 (Dan's go needed:
   it touches ns10).
2. `POST /v1/import`: read the live file, parse, build the model, **refuse
   unless the round trip holds** (dhcpres §6.1: render, semantic diff empty,
   comments included, `dhcpd -t` passes). Then propose the metadata (zone links;
   with the ns10 profile also ranges and twins) as the first draft, as dhcpres
   does.
3. The first deployment shows a textual diff with an empty semantic diff
   (dhcpres §6.3).
4. dhcpres stops being used for writes once the first Mooring deployment is
   applied; its `template/` is kept as an archive. The two must never both
   write: dhcpres would see drift and refuse, but the rule is stated anyway.

**Done (recorded 2026-12-01, Dan; leg 12).** Steps 1 to 4 happened on ns10
on 2026-11-29/30 with Dan's go at each step, through legs 8a/8b and
`deploy/README.md` rather than a leg-11 branch: the live file already
rendered byte-identical on import, so no layout-only first install was
needed; the first deployment (a test host) applied on 2026-11-30; dhcpres
is no longer used for writes and `template/` is the archive. A first hand
install before the first deployment is not required (8c's semantic drift;
confirmed by Dan, backlog B-065). Remaining ns10 items are tracked in the
backlog (B-048, B-053), not as a leg.

## 12. Security and operations

- Token: random 256-bit value, shown once at creation (`mooring-api token
  create`, run in the container), stored as a hash; rotation by creating a
  new one and deleting the old.
- TLS: self-signed certificate generated at first start, its fingerprint
  printed for `moor` to pin.
- Secrets: the TSIG secret is stored in the model (the database file is mode
  600 in a 700 volume), written only into the rendered file, write-only in
  the API, masked in every log line, problem detail and diff (dhcpres §10.1,
  R12 for what is a data channel).
- Backups are never pruned automatically (dhcpres safety notes); `GET
  /v1/deployments` lists them; pruning is a later feature.
- Logs: structured (JSON) to stdout for the container, secret-filtered; the
  audit log in SQLite.

## 13. Build order: legs, and repository layout

Parser first (Dan). The work is split into **legs** (Dan). Each leg has its
own topic branch, its own plan and a stated acceptance test, and **ends with
Dan's review and approval; the next leg does not start without it** (Dan).
The split is Claude's call; Dan may reorder or merge legs at any review. Legs 5 and 6 were each split into a and b (Dan, 2026-11-20).

| Leg | Branch (suggested) | Builds | Accepted when |
| --- | --- | --- | --- |
| 0 | `design/architecture` | this document | Dan approves it |
| 1 | `leg/1-lexer-cst` | lexer, CST with comments and positions, CST printer | the ns10 file and an anonymised fixture parse and print back byte-identical; comment attachment as dhcpres §5.8 |
| 2 | `leg/2-catalogue-statements` | catalogue of declarations and parameters (dhcpd.conf(5)), placement per scope, argument grammar; `dhcpd -t` 4.4.3-P1 test container; corpus | every statement × scope fixture agrees with dhcpd where dhcpd rejects; "accepted but no effect" entries cite their source |
| 3 | `leg/3-catalogue-options` | option catalogue (dhcp-options(5)), wire types, custom option definitions (R11) | as leg 2, for options |
| 4 | `leg/4-expressions` | typed expression language, conditional and event blocks (§5.5a) | every function/operator has a fixture; type errors refused; corpus agrees with dhcpd |
| 5a | `leg/5a-model-render` | typed region model for all regions, import, expression printer, renderer, semantic diff, render self-check (§5.4, §5.5) | ns10 file: import → render → equal (semantic diff empty, second render byte-identical); render self-check (§5.5) on every render |
| 5b | `leg/5b-semantics` | semantic analysis (§5.3): inheritance, references, containment, core checks (§5.7) | inheritance tests citing source; core checks on the ns10 fixture |
| 6a | `leg/6-store-api` | SQLite store (ent), drafts, batches, L1–L3, effects, diff, import, export, auth, TLS; endpoints for global and reservations | API tests for every endpoint; import of the ns10 fixture through the API; the secret appears in no output |
| 6b | `leg/6b-api-core-regions` | endpoints for option definitions, keys, zones, subnets, pools, comments | API tests for every endpoint |
| 7 | `leg/7-api-advanced-regions` | endpoints for shared networks, groups, classes/subclasses, failover peers, conditionals and events | API tests per region, including nesting and placement refusals |
| 8a | `leg/8a-api-container` | `mooring-api` image and compose file beside isc-dhcpd (config folder read-only), first import from the live file, live status, adopt of a supervised install, render to the data volume, install guide (Dan, 2026-11-21; notes `docs/design/leg-08a-api-container.md`) | end to end against a local isc-dhcpd container (never ns10) |
| 8b | `leg/8b-helper-deploy` | `mooring-helper` container, L4, deployments, restore, drift, reconcile; DDNS run-time feedback: after each deployment the helper reads dhcpd's log for DDNS update failures (rejected key, server not authoritative, unreachable) and the API reports them (Dan, 2026-11-20) | end to end against a local test container (never ns10) |
| 9 | `leg/9-profile-ns10` | profile mechanism and the `ns10` profile (§5.7) | dhcpres C2/pair/twin behaviour reproduced on the ns10 fixture |
| 10a–10d | `leg/10a-…` | web front end (front-end design §6; Dan, 2026-12-03) | as front-end design §6 |
| later | `leg/moor-client` | `moor` | commands against a local API instance |
| 11 | `leg/11-cutover-ns10` | install on ns10, import, first deployment (§11) | **only with Dan's explicit go at each ns10-touching step**  Done 2026-11-29/30 through legs 8a/8b (§11). |
| 12 | `leg/12-api-cleanup` | parked API minors (backlog), recording leg 11 (Dan, 2026-12-01) | gate green; backlog items closed or ruled |

Layout (Claude's call; module `github.com/oraclepython/mooring`):

```
cmd/mooring-api/  cmd/mooring-helper/  cmd/moor/
internal/conf/{lexer,parser,cst,catalogue,semantic,model,render,equiv}/
internal/store/  internal/api/  internal/validate/  internal/deploy/
internal/helperproto/  internal/client/
testdata/  deploy/  docs/
```

Tooling (Claude's call): current stable Go; `go test ./...`, `go vet`,
`staticcheck`, `gofmt -l` as the quality gate; every exported identifier has
a doc comment (dhcpres's docstring rule in Go form).

## 14. Left to the builder

- Library choices within the decisions: HTTP router (standard library
  `net/http` patterns are enough), migration runner, OpenAPI generation, CLI
  framework for `moor`.
- Exact JSON field names and URL encodings.
- How the CST maps to the typed model for constructs ns10 does not use.
- Whether shared helpers between `moor` and the API live in `internal/` or a
  public package.
- Test container image for `dhcpd -t` 4.4.3-P1.

## 15. Open questions for Dan

None blocking leg 1. To settle before the legs they affect:

- **Licence and visibility** (before others can use it): the repo is
  private; target-agnostic suggests an open-source licence and a public repo
  at some point. Dan's decision.
- ~~Access model~~ **Decided (Dan, 2026-11-20): one bearer token for v1**;
  named and read-only tokens are later work.
- The name; mTLS; one draft vs several named drafts; DHCPv6 later.
