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
13. **Global "As text"** is replaced by an "Other" tab (the read-only items) until a backend
    rendering exists (17e export).

## 3. Results

Merged 2026-12-12 (PR #78, main 4bbb93d) and deployed to ns10 the same evening on Dan's go
(README §11; backup `data.bak-99023d5`, `.env.99023d5`; images api `9c27ad2b…`, helper
`868c1191…`, leases `77802cb2…`; drift false, latest deployment unchanged).

| Task | Commits | What |
| --- | --- | --- |
| 1 | e9b997e | `ValueType` on every catalogue entry; `OptionType(format)` |
| 2 | 5f312e6 | `GET /v1/catalogue/parameters`, `/v1/catalogue/options` |
| 3 | d4ee179 | statement `name`/`value`, option `items`, both forms checked for agreement |
| 4a–4c | 7bb48bb, 16f7b6b, 30541ca, 7ba63ff | page object on the remaining lists, `{total, next}` on cursor lists, `?host=` on leases and DNS findings, subnet `usage`, B-167 backend |
| 5 | a85b488 | typed editors (`TypedField`, `DurationInput`, `ListField`), catalogue store, B-167 UI |
| 6 | 9e5fb93 | tabbed reservation page, old URLs redirect, `canonicalForm` for queued steps |
| 7 | 1e71de4 | tabbed subnet, pool and Global pages; Overview subnet usage |
| 8 | aad1397 | acceptance spec `e2e/typed.spec.ts`; entity tab rows labelled **Sections** (two navigations named Tabs made locators ambiguous) |
| 9 | f895c63, f85965a | review fixes: step state follows the URL, controlled `DurationInput`, options set by an expression flagged `expression` and edited as text, four catalogue types, value without name refused, `FlushError` passes through, no permits in the pool picker |

Checks before the merge: gofmt, vet, staticcheck, static build, pinned dhcpd
(`internal/conf`), every Go package except `internal/dhcpevent`, web (check, vitest 485,
build), e2e Proxy, RangesPanel and WebUI (6 specs). `internal/dhcpevent`
`TestServerTightAppendLoop` fails on `main` too: it depends on disk sync speed (#77, B-170).

Skipped: Global's "As text" tab (ruling 13); blocks editing (B-168).

## 4. Notes for later legs

- 17b2 (DHCP config entity pages) copies the tab pattern of `network/reservations/[id]/[tab]`:
  one `+page.svelte`, General kept mounted, `Tabs label="Sections"`, step state `$derived`
  from the URL, `canonicalForm` for old batch forms.
- Review minors deferred to B-169.
- The full gate needs `GOFLAGS=-timeout=40m` (the API tests exceed 10 minutes); Dan keeps
  `scripts/gate.sh` as is (2026-12-12).

## 5. Decision log

1. Leg notes, 2026-12-12, Dan: plan approved, with the 17b/17b2 split.
2. Rulings 1–2, 2026-12-12, Claude: both statement forms (and items with value) may be sent if they agree.
3. Ruling 13, 2026-12-12, Claude: Global gets an "Other" tab instead of "As text"; no backend renders the global scope yet (17e export will).
4. Task 8, 2026-12-12, Claude: entity tab rows are a navigation named "Sections", the area tabs stay "Tabs".
5. Task 9, 2026-12-12, Claude: options set by an expression carry `expression: true` and are edited as text; a `value` without `name` is a 400.
6. Gate, 2026-12-12, Dan: no gate timeout change, no backlog entry for the API-test speed-up.
7. Merge and deploy, 2026-12-12, Dan: "open 17b pr, merge it. If it can be deployed, do it."

