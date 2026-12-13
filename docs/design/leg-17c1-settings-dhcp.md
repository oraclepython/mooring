# Leg 17c1: Settings › DHCP server, impact notes, provenance — notes

Status: **done**: merged 2026-12-13 (PR #82, main bd3778d) and deployed to ns10 the same night (backup `data.bak-22c41d6`, `.env.22c41d6`).
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) (§2 G2, G8, G9,
G10; §4.3, §4.4, §4.5, §4.7; §6 row 17c).
Plan: [`../plans/leg-17c1-settings-dhcp.md`](../plans/leg-17c1-settings-dhcp.md).
Backlog: B-166. Branch `leg/17c1-settings-dhcp` from main 543b4bd.

## 1. Scope, and a proposed split

Design §6 gives 17c four backend pieces and the whole Settings area. Together they are larger
than 17b was, and they fall in two halves that touch different code:

| Part | Backend | UI | Touches |
| --- | --- | --- | --- |
| **17c1 (this leg)** | Settings sections in the catalogue (§4.3); impact notes (§4.4); provenance (§4.7) | Settings › DHCP server (five sections, notes, "set by hand"); reservations list `origin` and `lifecycle` filters (17a ruling 4) | `internal/conf/catalogue`, `internal/api` read side, history store |
| **17c2 (next)** | Mooring options store, first set (§4.5), each wired so a saved value takes effect; `GET /v1/settings/host` | Settings › Mooring (Interface · Sessions · Drift & deploy · Lifecycle & DNS clean-up · Retention · Host-managed), Account | `internal/store`, `cmd/mooring-api`, sessions, drift watcher, pruners, DNS sweep |

**Split as above (Dan approved 2026-12-12, naming 17c1 / 17c2)**, like 17b / 17b2. Until 17c2 lands the impact notes are
always on (the switch is a 17c2 Mooring option; the UI reads it when it exists). If Dan
prefers one leg, the plan grows by the 17c2 tasks and nothing below changes.

Out of scope: blocks editing (B-168); the B-169/B-171/B-172 minors; 17d/17e.

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **Settings sections in the catalogue.** Each parameter, permit and built-in option gains
   `section`: `server` (Server behaviour), `leases`, `ddns` (Dynamic DNS), `logging`, or
   `other` (Other global settings, the default). It is a fixed table in
   `internal/conf/catalogue` (the plan's task 1 lists every keyword; reviewed in the PR), served
   on both catalogue endpoints. Options default to `other`.
2. **Settings › DHCP server is a layout, never a filter (G10).** Its five pages read
   `GET /v1/global` and place every item by its catalogue section; an item the catalogue does
   not know (verbatim, unknown, expression forms) goes to Other, read-only, with the "kept as
   written" note. Edits use 17b's typed editors and go into the draft as today (`PATCH` with
   the draft ETag). Routes `/settings/dhcp/<section>`; the area's tab row becomes DHCP server ·
   Host lifecycle (Mooring and Account come with 17c2). `/config/global` stays the raw
   Global entity page.
3. **Impact notes endpoint.** `GET /v1/impact` (the global scope) and `GET /v1/impact?id=<id>`
   (kinds host, subnet, pool, shared-network, group, class, subclass; the kind comes from the
   id). Answer: `{id, kind, notes: [{kind: parameter|permit|option|verbatim, name, value,
   origin: here|inherited, from: {kind, id, name}|null, note}]}`: the items set here in body
   order, then the inherited ones by name. Computed from the draft (ETag returned) and the
   catalogue only. 400 `invalid_id` / `wrong_kind`, 404 as the other entity routes.
4. **Facts the notes use** (no new hand list). dhcpd's own evaluation order is already in
   `internal/conf/semantic` (`Chain`, `Effective`: ack_lease's scope order, hosts placed by
   fixed address); the notes reuse it. For a setting at scope S, every pool and reservation
   whose chain passes S either **takes** the value from S or has it **overridden** by a later
   scope (named). *Server-wide* = the catalogue allows it only globally; *no effect here* = the
   scope is in its `NoEffect`. Inherited values of a host or pool come from `Effective`; of a
   subnet, shared network or group from its enclosing declarations. Classes are not counted
   (their effect depends on matching).
5. **Sentence templates** (to be reviewed by Dan; the backend holds them, the UI only shows
   them). `{…}` are the draft's own values; a name list shows up to five, then "and N more".
   - N1 "Takes effect for {p} pools and {r} reservations." (zero parts dropped)
   - N2 "Overridden for {p} pools and {r} reservations by {names}."
   - N8 (neither) "No pool or reservation takes this value from here."
   - N3 "Inherited from {scope}, where it is {value}." (+ " It applies only when its
     condition or class matches." when conditional)
   - N4 "Server-wide: dhcpd reads it once at start; it takes effect when the next deploy
     restarts dhcpd."
   - N5 "dhcpd accepts this here but ignores it; it has effect in: {scopes}."
   - N6 "Kept as written: Mooring does not know this statement's effect."
   - N7 "Applies to clients that match this class, wherever they are."
   - N9 (`authoritative`) "dhcpd reads it per subnet or shared network, not per client."
   - N10 (a pool's own permit) "Controls which clients may get an address from this pool."
   - N11 (a class or conditional block may replace it) "Clients matching {names} may get
     another value." (review fix: a class is not an override for everyone)
   - N12 (the same scope sets it again later) "A later statement in this scope replaces it."
6. **Provenance.** History already records every entity change with its id and cause
   (`internal/history`), and global-scope changes in one `global` entry with `equiv` paths
   such as `Global/Param(default-lease-time)#0`. So no new recording: a store query returns,
   per entity id, the newest entry; entity GETs and the reservation list rows carry
   `last_change: {revision, cause, at}` (null when the history has none, e.g. pruned). Global
   items take theirs from the newest `global` entry whose change path names the item (task 3
   pins the path format with a test). The UI marks `cause = reconcile` as "set by hand";
   on an entity page the mark links to its History tab, on a global item it carries the
   revision and time as a tooltip (the history list has no per-revision view to link to).
7. **Reservation filters from 17a ruling 4.** `origin=hand|mooring` (hand = last change cause
   `reconcile`; mooring = any other cause or none) and `lifecycle=active|stale|not_tracked|never_seen` (the states of
   `GET /v1/lifecycle`), applied in the backend before paging; FilterBar selects on the
   reservations list.
8. **Accepted when** (design §6): notes match the draft in tests built from an ns10-like
   fixture (`testdata/conf/ns10-anon.conf`, no live copy); Playwright opens Settings › DHCP server, changes
   `default-lease-time` through the typed field, sees the note and the draft diff, and finds a
   hand-set item (reconciled in the test) marked "set by hand".

## 3. Results

| Task | Commits | What |
| --- | --- | --- |
| 1 | cd95659 | catalogue `section` (fixed table, every keyword covered by a test); on both catalogue endpoints |
| 2 | 4e77919 | `GET /v1/impact` on `semantic.Chain`/`Effective`; fixture: 2 pools, 70 placed hosts |
| 3 | 0bbefd7 | `LatestHistory`; `last_change` on 12 entity GETs, reservation rows, global items; reservation `origin` and `lifecycle` filters |
| 4 | 85fa4a5 | Settings › DHCP server (five sections), `ImpactNote`, `HandMark`, editor `section`/`after`/`heading` props, Settings area tabs |
| 5 | 12ddadd | "set by hand" beside entity titles (EntityPage, reservation, subnet, pool); reservation Origin/Lifecycle filters and column |
| 6 | 4caf6f8 | `e2e/settings.spec.ts`: typed edit with note and diff; hand edit reconciled shows "set by hand" |
| 7 | 9724c8e | class/conditional overrides (N11), same-scope duplicates (N12), notes matched by occurrence, `LatestHistory` selects only what it needs |

Checks: gate green after every task; `TestEndToEndWebUI` 9 passed, 2 skipped. Whole-branch
review (sonnet): 0 Critical, 2 Important (fixed in task 7), 9 Minor.

## 4. Notes for later legs

- Deferred minors (backlog at the checkpoint): global-item provenance can shift with `#n`
  ordinals and reads at most 1000 global entries; the lifecycle filter hides draft-only hosts
  and a lifecycle read error fails the list; Settings page keeps stale notes when
  `/v1/impact` fails and places items in Other until the catalogue loads; an unknown permit
  gets N8; `semantic` rebuilds its index per target; one target's evaluation error fails the
  whole `/v1/impact`; request structs accept and ignore `last_change`; verbatim words are
  shown unredacted (as `GET /v1/global` `other[]` already does); `/drift` needs a reload
  after Reconcile; impact test gaps (redaction, pool counts).
- The draft refuses no-effect placements (`L2-no-effect`), so N5 shows only for configs
  imported with them.
- 17c2: the Mooring options store and its first set; the impact-notes switch; host-managed
  values; Account (API tokens, read-only).

## 5. Decision log

1. Leg start, 2026-12-12, Dan: "start 17c"; notes and plan written, split into 17c1 / 17c2
   proposed.
2. Plan, 2026-12-12, Dan: "approved but name them 17c1 and 17c2. Otherwise, proceed. When
   done, open pr, merge and deploy."
3. Task 2 brief, 2026-12-12, Claude: notes built on `semantic.Chain`/`Effective` (dhcpd's
   ack_lease order, hosts placed by fixed address) instead of lexical nesting; templates
   reworded to "takes effect for / overridden for" pools and reservations (ruling 5).
4. Review fixes, 2026-12-13, Claude: a class or conditional value is not counted as an
   override for every client (N11), a repeated statement in one scope gets N12, notes carry
   an occurrence so repeated statements show their own.
