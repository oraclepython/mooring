# Leg 5b: Semantic Analysis — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Mooring understands what a configuration means: scope chains, effective values, references, containment, uniqueness and the core checks. Every rule is cited from ISC-DHCP 4.4.3-P1 and pinned by tests.

**Architecture:** A new package `internal/conf/semantic` over `model.Model`:
- `chains.go` (membership and scope chains);
- `effective.go` (inheritance);
- `refs.go`, `contain.go`, `unique.go`, `zones.go` (checks);
- `analyze.go` (the entry point and findings).

It is wired into `model.FromFile`'s import report and into `render.SelfCheck`'s callers for leg 6.

**Tech Stack:** Go 1.27 standard library; Docker only for `MOORING_DHCPD=1` tests.

**Spec:** [docs/design/leg-05b-semantics.md](../design/leg-05b-semantics.md) (binding; read first). Architecture §5.3, §5.7, §7.

## Global Constraints

- Branch `leg/5b-semantics`; never commit to `main`; do not push.
- Never read, print or quote anything under `template/`. Live-file tests report counts and finding IDs only.
- Every inheritance rule, every check and every severity cites ISC-DHCP 4.4.3-P1 `file:line` in a comment. ISC source: `/tmp/claude-1000/-home-daniel-workspace-mooring/e4300635-2046-4400-b860-740873a29a7b/scratchpad/isc-src/dhcp-4.4.3-P1`.
- Where dhcpd refuses a file at parse time (an unknown key, peer, class or group; an inconsistent subnet number and mask; a range outside its subnet), the semantic check is an **error**, and the corpus must show agreement (Task 6).
- Findings: `type Finding struct{ ID string; Check CheckID; Severity Severity; Path string; Msg string; Source string }`. There is no source text and no secret. `ID` = check plus a stable subject key.
- dhcpd image `wastrachan/dhcpd@sha256:12f3627115b13a2071ad07b7360e15cbf61020ff1310974129fccba963f122d4`; `DOCKER_CONTEXT=default` per command.
- Every exported identifier has a doc comment. Gate: `gofmt -l .` (no output), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, and `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./...` on tasks touching the corpus.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths only.

## Review Focus

1. Host placement is by `fixed-address`, not by where the block sits. A top-level host belongs to the subnet that contains its address (ns10's 70 hosts are top-level). Task 1.
2. Override order: host > class > pool > subnet > shared network > global. Also `default` vs `supersede`, and `prepend`/`append`. Each case has a test that cites `server/dhcp.c` / `common/options.c`. Task 2.
3. Conditional values (`if`, `switch`, `on`, class) are reported as conditional, never as definite. Task 2.
4. References and containment that dhcpd refuses at parse time are errors, and the corpus agrees. Task 3, Task 6.
5. ns10: the full findings list is reported for Dan (counts by check, IDs), and every finding is explained. Task 7.

---

### Task 1: Membership and scope chains

**Files:** Create `internal/conf/semantic/chains.go`; test `chains_test.go`.

**Interfaces:**
- Produces:
  - `type Scope struct{ Kind; Key string; Node any }`.
  - `func Chain(m *model.Model, target any) ([]Scope, error)`. For a host or pool: the ordered list of scopes dhcpd evaluates, earliest first, following `ack_lease` (`server/dhcp.c` :2255–2271, :2478).
  - `func HostSubnet(m, host) (*model.Subnet, bool)`, by `fixed-address`. Cite how dhcpd finds the subnet for a fixed address (`find_subnet` / `find_grouped_subnet`, `common/subnet.c` / `server/mdb.c`).
  - `func PoolSubnet(m, pool)`.
  - Classes are listed as `ConditionalClasses` on the chain, not inlined.
- Tests:
  - a top-level host is placed in the subnet that contains its address;
  - a host inside a group inside a shared network gets the group chain;
  - a pool chain;
  - a host whose address lies in no subnet (`ok=false`);
  - ns10: every host's subnet matches its fixed address.
- Commit "semantic: membership and scope chains (leg 5b)".

### Task 2: Effective values (inheritance)

**Files:** Create `effective.go`; test `effective_test.go`.

**Interfaces:**
- Produces:
  - `func Effective(m *model.Model, target any) (map[string]Value, error)`.
  - `type Value struct{ Value string /*canonical, secret masked*/; From string /*path*/; Conditional bool; Op string }`.
  - Keys are parameter names and `space.option` names.
  - Operators follow `common/options.c` `set_option` (:2373–2400):
    - `option` / `supersede` replace;
    - `default` sets only if unset;
    - `prepend` / `append` combine.
  - Anything reached only through an `if`, `switch`, `on` or class is `Conditional`.
- Tests, each citing its source line:
  - override order at every level;
  - `default` vs `supersede`;
  - `prepend` and `append`;
  - conditional values;
  - ns10: the `domain-name-servers` cases from dhcpres §5.3. Global 192.168.10.10; subnets 30 and 40 override with 192.168.10.6; hosts with a host-level override get their own value. The anonymised fixture keeps the IPs, so assert those.
- Commit "semantic: effective values with dhcpd's evaluation order (leg 5b)".

### Task 3: References and containment

**Files:** Create `refs.go`, `contain.go`; tests.

**Interfaces:**
- Check IDs:
  - `S-ref-key` (zone → key);
  - `S-ref-peer` (pool → failover peer);
  - `S-ref-class` (permits, subclass, add);
  - `S-ref-group` (host `group`);
  - `S-subnet-mask` (subnet number and mask consistent);
  - `S-range-outside` (range or pool outside its subnet);
  - `S-host-outside` (C1);
  - `S-subnet-overlap` (C8);
  - `S-pool-overlap` (C3).
- Severities and cites: error where dhcpd refuses at parse time (find and cite the `parse_warn` site); otherwise error with the dhcpres rule cited (C1, C3, C8).
- Tests: one positive and one negative case per check. Each parse-time refusal also gets a dhcpd probe, which goes into the corpus in Task 6.
- Commit "semantic: references and containment (leg 5b)".

### Task 4: Uniqueness, identity, zones (C4, C5, C6)

**Files:** Create `unique.go`, `zones.go`; tests.

**Interfaces:**
- Check IDs:
  - `S-dup-host-name`;
  - `S-dup-fixed-address`;
  - `S-dup-client-id`;
  - `S-dup-mac`: a MAC duplicated among hosts without a client ID (R10);
  - `S-host-no-identity` (C5);
  - `S-ddns-zone` (C6): forward and reverse zones for subnets with reservations when DDNS is on.
- For each, find what dhcpd does with duplicates (`server/mdb.c` `enter_host`; does a duplicate name warn?) and cite it. Where dhcpd refuses, it is an error; otherwise use the dhcpres rule.
- Tests per check.
- `S-ddns-zone` is an **error** (Dan, spec §2.2). Baseline-relative blocking is leg 6's job; here it is simply an error finding with a stable ID.
- ns10 expectations: no C6 findings. Reservations are only in subnets 30 and 40, which both have forward and reverse zones; assert this.
- Commit "semantic: uniqueness, identity, DDNS zones (leg 5b)".

### Task 5: Leftovers from legs 2–4

**Files:** Create `policy.go`; tests.

**Interfaces:**
- Check IDs:
  - `S-global-only` (`lease-id-format` / `db-time-format` outside the global scope);
  - `S-contradiction` (the earlier of a contradictory pair has no effect);
  - `S-group-hosts-noeffect`;
  - `S-authoritative-group` (no later subnet in that group);
  - `S-harmful-option`: a **warning** for `dhcp-option-overload`, `dhcp-requested-address`, `associated-ip` and any `agent.*` option (Dan's decision, spec §2.1). Each gets a fixed message stating dhcpd's actual behaviour, with its cite. These never block.
- Tests per check, citing the source.
- Commit "semantic: leftover rules from legs 2–4 (leg 5b)".

### Task 6: Analyze, import report, corpus

**Files:** Create `analyze.go`; modify `internal/conf/model/import.go` (the import report carries semantic findings), `internal/conf/catalogue/corpus*.go` (a `sem:` family), and the golden file.

**Interfaces:**
- `func Analyze(m *model.Model) ([]Finding, error)`: every check, deterministic order.
- Import calls it and adds the findings to `ImportReport.Semantic`. Import does **not** refuse on them; leg 6 decides baseline-relative blocking (R24).
- Corpus family `sem:<check>:<case>`: for each parse-time refusal from Task 3, a fixture dhcpd rejects that Mooring refuses (semantic error), plus a positive twin.
- The agreement rule extends to semantic errors. Regenerate the golden with `MOORING_DHCPD=1 … -update`.
- Commit "semantic: Analyze, import report, corpus (leg 5b)".

### Task 7: Leg close-out

- Run the gate; `go test -count=1 ./...`; `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...`; and the live round trip (count only).
- Run `Analyze` on ns10-anon and on the raw live file (IDs and counts only, never values), and list the findings for Dan in the leg notes §3 Results.
- Set Status to "built, awaiting Dan's review". Commit "leg 5b: notes, results, status". Stop.
