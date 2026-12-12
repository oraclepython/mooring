# Leg 17b: entity pages — notes

Status: **plan awaiting Dan's approval** (Dan: "start 17b", 2026-12-12).
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) (§2 G4, G5, G7;
§4.1, §4.3; §6 row 17b; §10.8 subnet usage). Plan:
[`../plans/leg-17b-entity-pages.md`](../plans/leg-17b-entity-pages.md). Backlog: B-166, B-167.
Branch `leg/17b-entity-pages` from main 60ba361.

## 1. Scope

The design's row 17b: the catalogue endpoints and structured statements (§4.3), the page
object on the remaining lists (§4.1), tabbed entity pages with typed options and statements
(G4, G7). Also the subnet usage the Overview was promised (§10.8) and the 17a review minors
(B-167).

**Proposed split (Claude's call, for Dan to confirm).** The DHCP config entities are mostly
new screens (groups, classes and subclasses, failover peers and shared networks have no
page today), as large again as the rest. So:

- **17b** (this plan): backend for all of 17b; shared typed editors; tabbed pages for
  reservation, subnet, pool and the Global scope; B-167.
- **17b2** (its own notes and plan after 17b ships): DHCP config area — Groups, Classes
  (with subclasses), Failover peers, Shared-network detail as new list + tabbed entity pages;
  Option definitions, Keys and Zones moved under `/config/…` with tabs. Uses 17b's backend
  and components unchanged.

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **Statement name and value.** Every statement in a response keeps `keyword` and `text`
   and gains `name` (the catalogue keyword it matches by longest prefix, e.g.
   `default-lease-time`, `allow unknown-clients`; first word when the catalogue does not know
   it) and `value` (the text after `name`, without the `;`, trimmed; `""` for a flag-less
   permit). Requests take `{"name", "value"}` wherever they take statement text today:
   `POST`/`DELETE …/statements` (`statement` **or** `name`+`value`; `replace` stays text,
   the UI has it from the GET) and the `statements` list of every `PATCH`
   (`{"text"}` **or** `{"name","value"}`). Both forms in one item must agree (whitespace
   aside), so a GET item sent back unchanged passes; disagreeing → 400 `invalid_value`.
   The backend joins `name value` and parses as today; the UI never
   splits or joins statement text (D1). Design §4.3 says `keyword`; `name` is a separate field
   because `keyword` is not the catalogue entry for every statement (a permit's `keyword` is
   its whole text, a pool permit's catalogue name is `allow members of` without the class).
2. **Option items.** An option whose catalogue format is an array of one element type
   (`IA`, `Ia`, `SA`, `BA`, …) gains `items` (each element's text,
   in their canonical form, as in `value`). `PUT …/options/{name}` and `PATCH` `options`
   accept `items` instead of `value`; the backend joins them with `, `. Both sent must
   agree, else 400 `invalid_value`. Expression options and other formats have no `items`.
   (No built-in option is an array of text, so no quoting is needed.)
3. **Value types.** The catalogue describes a value as
   `{"kind", "bits"?, "enum"?, "infinite"?, "format"?}` with kind one of `none`, `flag`,
   `uint`, `int`, `text`, `identifier`, `key-name`, `hex`, `ipv4`, `ipv4-or-host`,
   `domain`, `domain-list`, `duration` (seconds; `infinite` true when the word `infinite`
   is accepted), `enum`, `list` (with `of`: the element type) and `record` (several fields;
   `format` given; edited as text). Parameter types are recorded where the entries are built
   (`param(...)` takes a typed argument), not guessed from the grammar.
4. **Catalogue endpoints.** `GET /v1/catalogue/parameters?scope=<global|shared-network|
   subnet|pool|group|host|class|subclass>` — parameters and permits Mooring supports, each
   `{name, kind: parameter|permit, type, allowed[], no_effect[], repeatable, inherited,
   expression, meaning, sample}`; with `scope`, only entries dhcpd accepts there
   (`allowed` or `no_effect` includes it, so the UI can warn on no-effect). `GET
   /v1/catalogue/options?scope=…&space=…` — supported built-in options plus the draft's own
   definitions, each `{space, name, code, format, type, source: builtin|defined,
   definition_id?, meaning, no_effect[]}`. Both sorted by name, paged like every list (G5;
   no `limit` = all, which the pickers use). Unknown `scope` → 400 `invalid_value`.
5. **Remaining lists paged (§4.1).** `limit`/`offset`/`page` and `q` (name substring) on
   groups, classes, subclasses, keys, zones, option spaces, option definitions, failover
   peers, comments, watches, deployments, revisions, lifecycle and lease history; order by
   name, deployments and revisions newest first. The cursor lists (DHCP events, DNS
   findings, history, notifications) keep their cursor and add `page: {total, next}`.
6. **Host tabs data.** `/v1/leases?host=<id>` (leases whose MAC is the host's or whose
   address is one of its fixed addresses) and `/v1/dns/findings?host=<id>` (findings with
   that `host_id`). History uses the existing `entity`. Lifecycle comes with the host GET.
7. **Subnet usage (§10.8).** Each `GET /v1/subnets` item gains
   `usage: {size, pool, reserved, leased}`, counted by the code the address grid uses; the
   Overview gets a subnet-usage card from it.
8. **URLs.** `/network/reservations/<id>/<tab>`, `/network/subnets/<id>/<tab>`,
   `/network/pools/<id>/<tab>`, `/config/global/<tab>`; `…/new` for creation. The old
   detail URLs redirect (`/reservations/<id>` → `/network/reservations/<id>/general`,
   `/global` → `/config/global/options`), keeping `?edit=` for queued batch steps.
9. **Tabs.** Reservation: General · Options · Statements · Blocks · Leases · DNS ·
   Lifecycle · History. Subnet: General · Pools · Address map · Options · Statements ·
   Blocks · Reservations · History. Pool: General · Options · Statements · Blocks ·
   History. Global: Options · Statements · Blocks · As text. Tab counts only where the
   GET already has them. Leaving a General tab with unsaved changes asks first.
10. **Blocks tab is read-only** in 17b: the blocks' text from `GET …/blocks`. A blocks
    editor is new work for the backlog (B-168).
11. **Durations** show as number + unit (seconds, minutes, hours, days; the largest exact
    unit) and are sent in seconds; `infinite` is a checkbox where the type allows it. Unit
    conversion is presentation, not business logic.
12. **Statements Mooring cannot type** (catalogue `record`, expression form, unknown) show
    their text and are edited as text, as today.

## 3. Results

(filled in as the leg runs)
