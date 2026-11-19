# Leg 2: Statement Catalogue, Placement and Argument Grammar — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** One catalogue of every dhcpd.conf declaration and parameter, with placement, no-effect scopes and argument grammar taken from the 4.4.3-P1 source. A checker applies it to a parsed file, and a corpus proves it agrees with the real `dhcpd -t`.

**Architecture:** `internal/conf/catalogue` holds typed `Entry` values, a lookup by longest keyword prefix, small argument parsers, and `Check(*cst.File)`. `internal/conf/dhcpdtest` runs the pinned dhcpd image over a directory of files. The corpus generator builds one fixture per entry × scope. dhcpd's verdicts are committed as a golden file, so plain `go test` needs no Docker.

**Tech Stack:** Go 1.27 standard library; Docker only for `MOORING_DHCPD=1` tests.

**Spec:** [docs/design/leg-02-catalogue-statements.md](../design/leg-02-catalogue-statements.md) (leg notes, binding; read first), within [docs/design/2026-11-19-mooring-design.md](../design/2026-11-19-mooring-design.md) §5.2, §5.6, §7, §13.

## Global Constraints

- Branch `leg/2-catalogue-statements`; never commit to `main`; do not push.
- Never read, print or quote anything under `template/`. Fixtures are anonymised or hand-written.
- Messages in errors and findings never contain source text or argument values: they give a position, the catalogue keyword, the scope and a fixed text.
- Every catalogue entry has a non-empty `Source` that cites `file:line` in ISC-DHCP 4.4.3-P1. A `NoEffect` scope must cite the lookup site(s) that prove it.
- ISC source for research: `curl -fsSLO https://downloads.isc.org/isc/dhcp/4.4.3-P1/dhcp-4.4.3-P1.tar.gz` into a scratch directory outside the repo (sha256 `0ac416bb55997ca8632174fd10737fd61cdb8dba2752160a335775bc21dc73c7`). Never commit ISC source, apart from the extract in Task 4.
- dhcpd image: `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`. Docker on this laptop needs `DOCKER_CONTEXT=default`, so set it per command and never change the user's context.
- Every exported identifier has a doc comment. Gate: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths only.

## Review Focus

1. A startup-only parameter (`log-facility`, `ddns-update-style`, `lease-file-name`) inside a subnet: dhcpd accepts it silently and Mooring must refuse it as `L2-no-effect`. Task 4 `TestNoEffectStartupOnly`; corpus.
2. A bad argument in a secret-bearing statement (`secret` with junk) gives an `L2-args` finding whose message lacks the value. Task 3 and Task 6 `TestFindingsDoNotQuoteSource`.
3. Statements inside `if` / `on` bodies are not falsely refused before leg 4. Task 6 `TestDeferredContextsSkipped`.
4. Multi-word keywords resolve to the right entry: `not authoritative`, `allow unknown-clients`, `deny members of "c"` in a pool vs outside it, `failover peer`. Task 2 `TestLookupLongestPrefix`; Task 5 `TestPermits`.
5. The real files: `ns10-anon.conf` gives exactly 34 `L2-unknown` (`ddns-txt`) and nothing else; `features.conf` gives no findings, and both pass `dhcpd -t`. Task 6 and Task 7.

---

### Task 1: Neutral position and error package

**Files:**
- Create: `internal/conf/pos/pos.go`, `internal/conf/pos/pos_test.go`
- Modify: `internal/conf/lexer/token.go`, `internal/conf/lexer/lexer.go`, `internal/conf/parser/parser.go`, `internal/conf/cst/cst.go`, and the tests that name `lexer.Pos` or `lexer.Error`

**Interfaces:**
- Produces: `package pos` with `type Pos struct{ Offset, Line, Col int }`, `func (p Pos) String() string`, `type Error struct{ Pos Pos; Msg string }`, and `func (e *Error) Error() string`. The behaviour and text are exactly those of today's `lexer.Pos` and `lexer.Error`. `lexer.Token.Pos` becomes `pos.Pos`. `lexer.Lex` and `parser.Parse` return `*pos.Error`. `lexer.Pos` and `lexer.Error` are removed, with no aliases.

- [ ] **Step 1:** Move the two existing `Pos`/`Error` string tests from `lexer_test.go` into `pos_test.go`, unchanged apart from the package. Then run `go test ./internal/conf/pos/`. Expect FAIL (no package).
- [ ] **Step 2:** Create `pos.go`, then switch every use with `gofmt -r` or editor replace. `go test ./...` → PASS. No other behaviour may change.
- [ ] **Step 3:** Gate; commit "pos: neutral position and error types (leg 2)".

---

### Task 2: Catalogue core: scopes, entries, lookup, block scope

**Files:**
- Create: `internal/conf/catalogue/scope.go`, `internal/conf/catalogue/entry.go`, `internal/conf/catalogue/lookup.go`
- Test: `internal/conf/catalogue/lookup_test.go`

**Interfaces:**
- Consumes: `cst.Block` (`HeaderWords()`, `Keyword()`), `lexer.Token`.
- Produces:
  - `type Scope uint16` bitset: `Global, SharedNetwork, Subnet, Pool, Group, Host, Class, Subclass, Key, Zone, FailoverPeer` (in this order, `1<<iota`). `func (s Scope) String() string` gives the names in kebab-case, joined by `", "` (for example `"subnet, pool"`). `const AllDeclScopes = Global|SharedNetwork|Subnet|Pool|Group|Host|Class|Subclass`.
  - `type Kind uint8`: `Declaration, Parameter, Permit, Substatement, Deferred`.
  - `type Entry struct{ Keyword string; Kind Kind; Allowed, NoEffect Scope; Unsupported string; Args Grammar; Repeatable, Inherited bool; Meaning, Source, Sample string }`. `Grammar` is defined in Task 3; until then declare `type Grammar func([]lexer.Token) error` here and let Task 3 own its helpers.
  - `func Lookup(words []string) (*Entry, int, bool)`: the longest entry whose space-separated `Keyword` is a prefix of `words`. The int is how many words matched.
  - `func Entries() []*Entry` returns all entries in keyword order. Entries register through an unexported `register(e ...*Entry)` called from table files' `init`; registering a duplicate keyword panics.
  - `func BlockScope(b *cst.Block) (s Scope, deferred bool, ok bool)`. It maps a header to a scope: `shared-network, subnet, pool, group, host, class, subclass, key, zone`, and `failover peer` (two words). `if, elsif, else, on, switch` give `deferred=true`. Anything else gives `ok=false`.

- [ ] **Step 1: Failing tests.** `TestLookupLongestPrefix` registers test entries `allow`, `allow unknown-clients`, `failover peer` and `not authoritative` in a test-only table via an exported-for-test hook in `export_test.go`. It asserts:
  - `["allow","unknown-clients"]` → `allow unknown-clients`, n=2;
  - `["allow","bootp"]` → `allow`, n=1;
  - `["failover","peer","\"p\""]` → n=2;
  - `["nonsense"]` → not found.

  `TestBlockScope` parses `subnet 192.0.2.0 netmask 255.255.255.0 { }`, `failover peer "p" { }`, `if a = b { }` and `frobnicate { }` with `parser.Parse` and asserts `Subnet`, `FailoverPeer`, deferred, and `!ok`. `TestScopeString`: `(Subnet|Pool).String() == "subnet, pool"`.
- [ ] **Step 2:** `go test ./internal/conf/catalogue/` → FAIL.
- [ ] **Step 3:** Implement. Tables come in Tasks 4–5, so the real table may be empty here.
- [ ] **Step 4:** PASS; gate; commit "catalogue: scopes, entries, lookup (leg 2)".

---

### Task 3: Argument grammar primitives

**Files:**
- Create: `internal/conf/catalogue/args.go`
- Test: `internal/conf/catalogue/args_test.go`

**Interfaces:**
- Consumes: `lexer.Token`, `Grammar` from Task 2.
- Produces constructors that return `Grammar`, each documented with the ISC function it mirrors (`common/parse.c` `file:line`):
  - `Flag()` (`f`), `LeaseTime()` (`T`), `Uint(bits int)` (`L`/`S`/`B`; `l`/`s`/`b` signed if present), `Text()` (`t`, quoted string), `IPv4OrHost()` (`I`), `Enum(values ...string)` (`N`), `Domain()`, `IPv4()`, `MAC()` (colon hex, 1–16 octets as `parse_hardware_param` allows), `HardwareType()` (`ethernet`, `token-ring`, `fddi`, `infiniband`), `Base64()` (joins adjacent tokens without trivia between them), `Seq(gs ...Grammar)`, `Opt(g Grammar)`, `List(g Grammar)` (comma-separated, one or more), `Literal(words ...string)`, `None()` (no arguments).
  - `X`, `U`, `k` and `6` grammars follow the source. `6` exists only for completeness and is used by `Unsupported` entries.
  - A Grammar receives the statement's significant tokens after the matched keyword, excluding `;`, and returns `nil` or an error with a fixed message such as `"expected an IPv4 address"`. It never includes token text.

- [ ] **Step 1: Failing tests.** `TestGrammars` is table-driven: (grammar, input text → ok/err). For each primitive, include at least 2 accepted and 2 rejected forms, taken from what the cited ISC function accepts. Examples:
  - `Flag`: `on`, `off`, `true`, `false` ok; `maybe` err.
  - `LeaseTime`: `86400` ok, `-1` err, plus `infinite` only if the source accepts it.
  - `Uint(16)`: `65535` ok, `65536` err.
  - `IPv4`: `192.0.2.1` ok, `192.0.2` err.
  - `MAC`: `00:a0:c9:00:00:01` ok, `00:zz` err.
  - `Base64`: the lexer's split of `abc+/==` ok.
  - `Enum("none","interim","standard")`: `standard` ok, `ad-hoc` err.

  Use `lexer.Lex` on the input and drop trivia. `TestGrammarErrorsDoNotQuote`: the error text for input `S3CR3T!` never contains `S3CR3T`.
- [ ] **Step 2:** FAIL → **Step 3:** implement, citing sources → **Step 4:** PASS; gate; commit "catalogue: argument grammar primitives (leg 2)".

---

### Task 4: Parameter table (server option space)

**Files:**
- Create: `internal/conf/catalogue/parameters.go`, `testdata/isc/server-options.txt`
- Test: `internal/conf/catalogue/parameters_test.go`

**Interfaces:**
- Consumes: `register`, the Task 3 grammars, `Scope`.
- Produces: 103 `Kind: Parameter` entries, one per `server/stables.c` `server_options[]` row.
  - `Args` comes from the format letter.
  - `Allowed`/`NoEffect` come from the lookup sites, with `Source` citing the stables.c row and every lookup site.
  - `Unsupported` is set for the IPv6-only rows (`dhcpv6-*`, `preferred-lifetime`, `limit-addrs-per-ia`, `limit-prefs-per-ia`, `prefix-length-mode`, `dhcpv6-set-tee-times`, `use-eui-64`, `persist-eui-64-leases`, `ddns-local-address6`, `local-address6`, `bind-local-address6`, `ddns-dual-stack-mixed-mode` if v6-only per source) and for all `ldap-*` rows.
  - `Repeatable: false`.
  - **Keywords that are server-option rows and also have their own case** in `parse_statement` or `parse_executable_statement` (for example `authoritative`): Task 4 owns the entry. Its scopes come from that dedicated case (`authoritative` is rejected in `Host`), citing both places. Task 5 never registers them again.
  - `testdata/isc/server-options.txt` is a committed extract with one line per row: `name format code`, in source order. Make it with an awk one-liner over stables.c and note the command in the file's first line as a comment.

- [ ] **Step 1: Research and record.** For each server option code `SV_*`, find every `lookup_option(&server_universe, …, SV_X)` site in `server/*.c`. Classify:
  - **startup-only**: read only in `server/dhcpd.c` during configuration from the root group's options, or other once-only reads. These get `Allowed: Global` and `NoEffect: AllDeclScopes &^ Global`.
  - **per-lease**: evaluated with the lease's or packet's option state, so every scope applies. These get `Allowed: AllDeclScopes`, minus any scope where dhcpd never evaluates it, which goes to NoEffect, citing why.
  - **unused**: never looked up. These get `NoEffect` in every scope.

  Write this classification as the entries' `Source` and `Meaning`. Mark any case you cannot decide with a `// UNSURE:` comment and list it in the report. Do not guess.
- [ ] **Step 2: Failing tests.**
  - `TestParametersMatchISC` reads `testdata/isc/server-options.txt` and asserts the parameter entries are exactly those 103 names, with the grammar the format letter implies.
  - `TestNoEffectStartupOnly`: `log-facility`, `ddns-update-style`, `lease-file-name`, `pid-file-name`, `omapi-port` have `Allowed == Global`, a non-empty `NoEffect` including `Subnet`, and a `Source` citing `server/dhcpd.c`.
  - `TestPerLeaseEverywhere`: `default-lease-time`, `max-lease-time`, `ddns-hostname`, `use-host-decl-names` are allowed in `Host`.
  - `TestUnsupported`: every `ldap-*` and `dhcpv6-*` entry has `Unsupported != ""`.
  - `TestEverySourceCited`: every entry's `Source` matches `^server/stables\.c:\d+` and each `NoEffect != 0` entry cites at least one other `file:line`.
- [ ] **Step 3:** FAIL → implement → PASS. Gate. Commit "catalogue: server parameters with effect scopes (leg 2)".

---

### Task 5: Declarations, substatements, permits, deferred keywords

**Files:**
- Create: `internal/conf/catalogue/declarations.go`
- Test: `internal/conf/catalogue/declarations_test.go`

**Interfaces:**
- Produces entries, each with `Source` citing `server/confpars.c` or `common/parse.c`:
  - **Declarations:** `host`, `group`, `shared-network`, `subnet`, `pool`, `class`, `subclass`, `failover peer`, `key`, `zone`, `include`, `range`, `hardware`, `fixed-address`, `not authoritative` (`authoritative` itself is Task 4's), `server-identifier`, `server-duid` (Unsupported: v6), `lease-id-format`, and every other keyword `parse_statement` handles in its switch. Each has `Allowed` exactly as the scope checks in `parse_statement` and `parse_*_declaration` dictate.
  - **Substatements:** `algorithm`, `secret` in `Key`; `primary`, `secondary`, `key` in `Zone` (`primary6`/`secondary6` Unsupported); every `failover peer` substatement from `parse_failover_peer` in `FailoverPeer`; `match`, `spawn`, `lease limit` in `Class`.
  - **Permits:** the `allow` / `deny` / `ignore` forms that are parameters (`allow unknown-clients`, `allow bootp`, `allow booting`, `allow leasequery`, `allow client-updates`, `allow duplicates`, `allow declines`, …) map to their server options (`common/parse.c` ALLOW/DENY/IGNORE case). Pool permits (`allow|deny members of "<class>"`, `known-clients`, `unknown-clients`, `known clients`, `unknown clients`, `dynamic bootp clients`, `authenticated clients`, `unauthenticated clients`, `all clients`, `after <date>`) are `Allowed: Pool` only (`server/confpars.c` `parse_pool_statement` / `get_permit`). Every permit is `Repeatable: true`.
  - **Deferred** (`Kind: Deferred`, all scopes, no grammar): `option`, `if`, `elsif`, `else`, `switch`, `case`, `default`, `on`, `set`, `unset`, `eval`, `log`, `execute`, `return`, `supersede`, `prepend`, `append`, `send`, `add`, `break`, `define`.
  - **DHCPv6 declarations** (`subnet6`, `range6`, `prefix6`, `pool6`, `fixed-address6`, `fixed-prefix6`; v6 *parameters* such as `prefix-length-mode` are Task 4's): `Unsupported: "DHCPv6 is not supported (architecture non-goal)"`.
  - Each entry has a `Sample` that is valid for dhcpd in its first allowed scope.

- [ ] **Step 1: Failing tests:**
  - `TestDeclarationScopes`: `host` not allowed in `Host|Class`; `pool` allowed in exactly `Subnet|SharedNetwork`; `range` in exactly `Subnet`; `failover peer` in exactly `Global|SharedNetwork`; `authoritative` not in `Host`.
  - `TestPermits`: `allow unknown-clients` is a Permit allowed in `Global`; `allow members of` is allowed in exactly `Pool`; `deny known-clients` resolves through `Lookup` to the pool permit.
  - `TestSubstatements`: `secret` is allowed only in `Key`, and its `Args` accepts a split base64.
  - `TestDeferredAndUnsupported`: `if` is Deferred; `subnet6` is Unsupported.
  - `TestEverySourceCited` from Task 4 now covers these too, with the pattern widened to `^(server|common)/[a-z0-9_]+\.c:\d+`.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: declarations, substatements, permits (leg 2)".

---

### Task 6: The checker

**Files:**
- Create: `internal/conf/catalogue/check.go`
- Test: `internal/conf/catalogue/check_test.go`

**Interfaces:**
- Consumes: `cst.File`, `cst.Statement.Words()`, `cst.Block.HeaderWords()`, `Lookup`, `BlockScope`, `Entry.Args`.
- Produces:
  - `type Finding struct{ Check string; Pos pos.Pos; Keyword string; Scope Scope; Msg string }`.
  - `func (f Finding) String() string` → `"<line>:<col> <check> <keyword> in <scope>: <msg>"`.
  - `func Check(f *cst.File) []Finding` returns findings in file order.

  The check IDs are `L2-unknown`, `L2-placement`, `L2-no-effect`, `L2-unsupported`, `L2-args` and `L2-repeat`, as in the leg notes §5. An `L2-placement` message names the allowed scopes (`"allowed in: subnet, shared-network"`). For `L2-unknown`, `Keyword` is `""` and the message is `"not a dhcpd statement"`.

  How the checker treats statements and blocks:
  - A block is checked as a statement in the parent's scope, using its header words, and then its body is walked in the block's own scope.
  - Deferred keywords and the bodies of deferred blocks are skipped.
  - `Repeatable` is enforced per scope instance, keyed by the entry keyword.

- [ ] **Step 1: Failing tests:**
  - `TestCheckCases` (input → `[]string` of `Finding.String()`):
    - `subnet 192.0.2.0 netmask 255.255.255.0 { log-facility local7; }` → one `L2-no-effect log-facility in subnet`;
    - `host h { authoritative; }` → `L2-placement`;
    - `host h { hardware ethernet 00:zz; }` → `L2-args`;
    - `default-lease-time 60; default-lease-time 70;` → `L2-repeat` at the second;
    - `frobnicate 1;` → `L2-unknown`;
    - `subnet6 2001:db8::/64 { }` → `L2-unsupported`;
    - `pool { range 192.0.2.10 192.0.2.20; }` at top level → `L2-placement` for `pool`;
    - `allow unknown-clients; allow bootp;` → none.
  - `TestDeferredContextsSkipped`: `if exists user-class { frobnicate 1; host h { } }` gives no findings.
  - `TestFindingsDoNotQuoteSource`: `key k { secret S3CR3T!!; }` and `frobnicate S3CR3T;` give findings whose `String()` lacks `S3CR3T`.
  - `TestCheckNS10Fixture`: on `testdata/conf/ns10-anon.conf`, exactly 34 findings, all `L2-unknown`, each on a line whose first word is `ddns-txt`.
  - `TestCheckFeaturesFixture`: comes in Task 7, after `features.conf` is corrected.
- [ ] **Step 2:** FAIL → implement → PASS. Gate. Commit "catalogue: L2 checker over the CST (leg 2)".

---

### Task 7: dhcpd harness and real-file verification

**Files:**
- Create: `internal/conf/dhcpdtest/dhcpdtest.go`, `internal/conf/dhcpdtest/dhcpdtest_test.go`
- Modify: `testdata/conf/features.conf`, `testdata/conf/features.comments.golden` (regenerate), `internal/conf/catalogue/check_test.go`

**Interfaces:**
- Produces:
  - `const Image = "wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4"`.
  - `func Enabled() bool` returns `os.Getenv("MOORING_DHCPD") == "1"`.
  - `func Verify(dir string) (map[string]bool, error)`: file base name → dhcpd accepted. It makes one `docker run --rm --network none --read-only -v <dir>:/c:ro --entrypoint sh <Image> -c '<loop>'` call. The loop runs `dhcpd -t -4 -q -cf "$f" >/dev/null 2>&1` for each `/c/*.conf` and prints `<base> <rc>`. `DOCKER_CONTEXT` is inherited from the environment. dhcpd output is never returned (fixtures may hold sample secrets).

- [ ] **Step 1: Fix `features.conf`** so that `dhcpd -t` accepts it. Fix the `option text` statement (use a real string option such as `option domain-name`), and remove the `include` line, because leg-1 parser tests cover `include` separately. Re-run the leg-1 golden with `-update` and confirm the change is only the comment line/col shifts you expect. Check by hand with `DOCKER_CONTEXT=default docker run … dhcpd -t` until it passes.
- [ ] **Step 2: Failing tests:**
  - `TestRealFilesAcceptedByDhcpd` (skips unless `Enabled()`): `Verify` over a temporary directory holding copies of `ns10-anon.conf` and `features.conf` gives `true` for both, plus a deliberately broken copy (`host h { authoritative; }`) giving `false`.
  - In `check_test.go`, `TestCheckFeaturesFixture`: `Check` on the corrected `features.conf` gives no findings.
- [ ] **Step 3:** Implement. Run `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/dhcpdtest/ ./internal/conf/catalogue/` → PASS, and plain `go test ./...` → PASS (dhcpdtest SKIP). Gate. Commit "dhcpdtest: pinned dhcpd -t harness; features.conf passes dhcpd (leg 2)".

---

### Task 8: Corpus generator and agreement tests

**Files:**
- Create: `internal/conf/catalogue/corpus.go`, `internal/conf/catalogue/corpus_test.go`, `testdata/corpus/dhcpd-verdicts.golden`

**Interfaces:**
- Consumes: `Entries()`, `Entry.Sample`, `Check`, `parser.Parse`, `dhcpdtest.Verify`/`Enabled`.
- Produces:
  - `type Fixture struct{ Name, Text string }`. `Name` is `"<keyword with spaces as _>@<scope>"`.
  - `func Corpus() []Fixture`: one fixture per non-Deferred entry × scope in `Global, SharedNetwork, Subnet, Pool, Group, Host, Class, Subclass` (Substatements: × `Key, Zone, FailoverPeer` too). Each fixture is a minimal config that dhcpd accepts when the statement is removed. It wraps `<keyword> <Sample>;` (or the block form for declarations) in the scope's skeleton.

    The skeletons are fixed text in `corpus.go`, using documentation addresses:
    - subnet `192.0.2.0/24`;
    - pool inside it;
    - shared-network holding a subnet;
    - group; host `h` with `hardware ethernet 00:00:5e:00:53:01`;
    - class `"c"` with `match if exists user-class`;
    - subclass `"c" "x"`;
    - key `k` with `algorithm hmac-sha256` and secret `AAAA…=` (a fixed fake);
    - zone `example.net.` with `primary 192.0.2.53`;
    - a failover peer with the minimum required substatements.
  - `func MooringAccepts(fx Fixture) bool` returns true when `Check(parser.Parse(fx.Text))` has no finding.

- [ ] **Step 1: Skeleton test first.** `TestSkeletonsAcceptedByDhcpd` (skips unless `Enabled()`): every scope skeleton, with no statement added, is accepted by dhcpd, and Mooring's `Check` gives no findings for it.
- [ ] **Step 2: Golden.** `TestCorpusAgainstDhcpd` (skips unless `Enabled()`): it writes `Corpus()` to a temporary directory, runs `Verify`, and compares with `testdata/corpus/dhcpd-verdicts.golden`, which has one sorted line per fixture: `<name> accept|reject`. With `-update` it rewrites the golden. Generate it, then commit it.
- [ ] **Step 3: Agreement.** `TestCorpusAgreement` runs always and needs no Docker. For each golden line:
  - **reject** ⇒ `!MooringAccepts(fx)`.
  - **accept** and `!MooringAccepts(fx)` ⇒ the entry is `Unsupported`, or the scope is in `entry.NoEffect`, or Mooring's finding is `L2-args` caused by a skeleton limitation. The last case is not allowed: fix the sample instead.
  - Report every disagreement as `"<fixture>: dhcpd <verdict>, mooring <verdict>"`.
- [ ] **Step 4:** Iterate on catalogue entries until agreement holds. Each fix to an entry cites the source line that justifies it. If dhcpd and the source disagree, dhcpd wins for "rejects"; record the case as a `// NOTE:` on the entry and in the report.
- [ ] **Step 5:** `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/catalogue/` → PASS; plain `go test ./...` → PASS. Gate. Commit "catalogue: corpus with dhcpd verdicts and agreement test (leg 2)".

---

### Task 9: Leg close-out

**Files:**
- Modify: `README.md` (Development section: the `MOORING_DHCPD=1` tests, `DOCKER_CONTEXT`, corpus `-update`), `docs/design/leg-02-catalogue-statements.md` (Status line)

- [ ] **Step 1:** Update the README.
- [ ] **Step 2:** Full verification:
  - the gate;
  - `go test -count=1 ./...` (the dhcpd tests SKIP);
  - `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...` (all PASS);
  - a count of the entries per Kind, and of the corpus fixtures with their accept/reject split, for the summary.
- [ ] **Step 3:** Set Status to "built, awaiting Dan's review". Commit "leg 2: README, status". Stop; do not push or start leg 3.
