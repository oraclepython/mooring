# Mooring: UI redesign (leg 17)

Status: **approach and design agreed with Dan, 2026-12-12** (brainstorm
session with mockups). Dan asked for this document to be written and leg
17a to start, merge and deploy without a further question (he was away);
the reviewer's open points below are therefore **Claude's calls**, marked
as such, for Dan to correct on return.

Marks as in the other design documents: **(Dan)** decided by Dan,
**(Claude's call)** proposed by Claude, open to correction.

This document amends `2026-12-03-frontend-design.md` (§9 below). Its
directives D1–D7 stay binding: **business logic lives in the backend**
(D1), full parity with the API (D2), multi-step work as one batch (D3).

Prototype: [`mockups/17-prototype.html`](mockups/17-prototype.html), a
self-contained clickable page (open it in a browser; example data only).
It is the reference for layout, grouping and the look; it is not a pixel
specification.

## 1. Intent

Dan finds the current UI subpar compared with other admin front ends
(Dan). The functions stay the same; screens are regrouped and reworked so
the UI is easier to use, and the backend gains what the new screens need
(Dan: "functionality should stay overall the same", changes only where the
new UI needs them). Same engine: Svelte 5 + SvelteKit, static, embedded in
`mooring-api` (Dan).

What bothers Dan today (Dan):

1. The landing page is the globals page.
2. Statements are edited as one string, not as a name field and a value
   field; option names are free text.
3. No tabs inside an entity (e.g. a reservation's options, statements,
   leases, history).
4. Lists are not paginated. **Pagination is built in the backend first**,
   as a returned object, then used by the UI (Dan).
5. No general options menu for Mooring's own settings or the DHCP
   server's main settings.

Inspiration (Dan): Red Piranha's DHCP server app (typed fields with units,
defaults from the parent, hint notes, a plain settings tab, reserve from a
known device). Inspired by, not copied (Dan).

## 2. Decisions from the session

- **G1. Layout: a vertical area bar plus in-page tabs (Dan: "B, but with
  the bar vertical").** A narrow left bar with the areas **Overview ·
  Network · DHCP config · Operations · Monitoring · Settings** (Settings at
  the bottom). Each area's screens are a row of tabs at the top of the
  page; an entity page has a second row of tabs for its parts.
- **G2. Areas and their tabs** (as in the prototype):
  - Network: Subnets · Pools · Reservations · Leases · Shared networks ·
    Address map.
  - DHCP config: Global · Classes · Groups · Option definitions · **Keys ·
    Zones** (separate tabs; Dan: not combined) · Failover peers. Classes
    and Groups separate too (Claude's call, same reason).
  - Operations: Draft (Changes · Diff vs deployed · Test) · Batch · Deploy ·
    Deployments · Revisions · Drift.
  - Monitoring: Live log · DHCP events · DNS · Lifecycle · History ·
    Notifications.
  - Settings: DHCP server (Server behaviour · Leases · Dynamic DNS ·
    Logging · Other global settings), Mooring (Interface · Sessions · Drift
    & deploy · Lifecycle & DNS clean-up · Retention · Host-managed,
    read-only), Account (API tokens, read-only).
  - **Changed 2026-12-23 (Dan, issues #186, #187): one screen, one menu.**
    The DHCP server sections are in DHCP config › Global settings, together
    with the global blocks; Settings holds only Mooring and Account, and
    Lifecycle is under Monitoring only.
    DHCP config stands above Network in the area bar, following the natural
    scope of changes (Dan, same day).
- **G3. Overview is the home page** (`/`): dhcpd state, drift, draft,
  things needing attention, subnet usage, recent deployments, latest events.
- **G4. Entity pages with tabs.** Reservation: General · Options ·
  Statements · Blocks · Leases · DNS · Lifecycle · History. Subnet:
  General · Pools · Address map · Options · Statements · Blocks ·
  Reservations · History. The other entities follow the same pattern.
- **G5. Pagination everywhere (Dan).** Every list, including tabs inside an
  entity page (a host's leases and history), is paged by the backend. The
  backend returns a page object; filtering and sorting happen in the
  backend.
- **G6. Filters apply on a button (Dan: "Apply"/"Go"; "beautiful").** A
  filter bar holds values until **Apply** (or Enter in the text box);
  **Reset** clears. Applied filters show as removable chips; a changed but
  unapplied filter is marked "not applied". Applying returns to page 1.
  Applied filters and the page live in the URL query (Back and bookmarks
  work). Paging and page size act at once (navigation, not filtering).
- **G7. Structured options and statements (Dan).** Option: name picked
  from the known definitions (type shown), "applies as"
  (option/supersede/default/prepend/append), value in typed inputs (a list
  of addresses as one input per address). Statement: parameter picked from
  dhcpd's parameter list, **filtered to those allowed in the scope**, value
  in a typed input; durations as number + unit.
- **G8. Settings › DHCP server** (since 2026-12-23 DHCP config › Global
  settings) is a friendly view of the global scope;
  its edits go into the draft like any other edit. **Impact notes (Dan):**
  each setting, option and statement can show a note describing its
  effect **on the current configuration, not an example**; the notes can be
  switched off in Settings › Mooring › Interface (Dan: "enabled/disabled
  from general options").
- **G9. Settings › Mooring: every hard-coded tunable becomes an option
  (Dan).** Session timeouts, drift safety-net, restart wait, retention and
  the like; saved at once, audited, not part of the draft. Values that
  would let the UI cut Mooring off from itself (listen address, data
  folder, sockets, tokens) are shown read-only (Claude's call).
- **G10. Hand edits are first-class (Dan asked; answer accepted).** A
  setting or reservation added by editing `dhcpd.conf` and reconciling
  shows like any other, with a "set by hand" marker linking to the
  reconcile revision. Everything set in a scope appears somewhere: the
  Settings sections are a layout over the full data, never a filter, with
  "Other global settings" as the catch-all. Unknown-but-kept statements
  (verbatim, e.g. `ddns-txt = …`) show read-only with a "no effect" note.
- **G11. Deploy console (Dan's idea, agreed).** A Deploy screen shows the
  steps (test, backup, install, restart, start marker, first ACK) as the
  backend reports them, the diff being deployed and the live masked dhcpd
  log; a standing **Monitoring › Live log** shows the same stream.
- **G12. Export (Dan).** List pages export the **applied filter selection**
  as CSV and as the **dhcpd.conf block** Mooring would write, generated on
  demand by the backend from the current draft, secrets masked.
- **G13. API root `/api` (Dan).** The API is served at `/api/v1`;
  `/v1` stays as an alias until every client has moved, then is retired.
  The UI uses `/api/v1`.
- **G14. Header FQDN (Dan).** The top-left instance label shows the FQDN
  of the server as resolved by the authoritative DNS, not the fixed label.
- **G15. Reverse proxy (Dan).** Mooring runs on its **own hostnames**
  behind Pangolin: `mooring.apps.homelab.org` (internal) and
  `mooring.dcrouter.org` (public); no sub-path. **Mooring keeps its own
  token login; Pangolin passes `/api/*` through** for bearer clients (Dan).
  Security is Pangolin's job; Mooring must *work* behind it.

## 3. Approaches (how it is built)

| Approach | Trade-off | Verdict |
| --- | --- | --- |
| A. All backend work first, then the whole new UI in one leg | Clean split, but nothing visible for a long time and a UI leg too large to review | rejected |
| **B. Slices by area; in each leg the backend part first, then its screens** | Each leg ships something usable and deployable; matches one-leg-at-a-time; old and new screens coexist until replaced | **chosen (Dan)** |
| C. Whole redesign on one long-lived branch | Drifts from `main`, cannot ship in parts, hard to merge | rejected |

## 4. Backend work (all of it serves the UI; D1 holds)

### 4.1 Page object (G5)

- Every list endpoint accepts `limit` and `offset`, plus its own filter
  parameters, and answers with its existing top-level array **unchanged**
  plus a `page` object: `{"total": n, "offset": o, "limit": l}` (Claude's
  call: additive, so `mooring-leases`, Postman and the current UI keep
  working). No `limit` means every item (today's behaviour) and `page`
  still carries `total`.
- Lists that already page by time with a `before` cursor (DHCP events, DNS
  findings, history) keep the cursor and add the same `page` object
  (`total` of the filtered set, `next` cursor). Claude's call: offset paging
  for configuration lists (small, ordered by the backend), cursors for
  append-only logs.
- `limit` 1..500 (400 `invalid_range` otherwise); a stable backend order
  per list (documented); the total is that of the filtered set.
- Filters are parameters of the list (e.g. reservations: `q` matching
  name, MAC or address; `subnet` id; `lifecycle`; `origin`), validated by
  the backend; unknown values are a 400 naming the parameter.

### 4.2 API root and reverse proxy (G13, G15)

- `/api/v1/...` is served exactly as `/v1/...`: the server maps the prefix
  before authentication, so routes, scopes (`leases` tokens), audit,
  limits and problem documents are identical. Audit and logs record the
  canonical `/v1/...` path (Claude's call). The SPA fallback never answers
  under `/api/`: an unknown `/api/...` path is a problem-document 404.
- **Allowed origins:** `MOORING_ALLOWED_ORIGINS`, a comma-separated list of
  origins (`https://mooring.apps.homelab.org,https://mooring.dcrouter.org`).
  A cookie-authenticated write (and the login) passes the CSRF check when
  its `Origin` equals the request's own origin (today's rule) **or** is in
  the list. Empty list: today's behaviour.
- **Trusted proxies:** `MOORING_TRUSTED_PROXIES`, a list of CIDRs. Only for
  a request whose TCP peer is in the list, Mooring takes the client address
  from `X-Forwarded-For` (rightmost address not in the list) for audit and
  the 401 aggregate, and the scheme and host from `X-Forwarded-Proto` /
  `X-Forwarded-Host` for "the request's own origin". From any other peer
  the headers are ignored. Empty list: today's behaviour.
- These two are host-managed (compose.yml), shown read-only in Settings.
- **Long requests:** the deploy, restore and dhcpd restart calls wait for
  dhcpd; a proxy may cut a request idle for 60 s. Leg 17d changes them to
  answer `202` with the operation's id and report progress and the result
  over the event stream (§4.6); until then `deploy/README.md` documents the
  proxy timeout to set (Claude's call: ≥ 180 s for Mooring's route).
- The event stream already sends `X-Accel-Buffering: no` and heartbeats.
- Cookies stay host-only (no `Domain`), so each hostname has its own
  session; nothing to change.
- Pangolin → ns10 uses Mooring's self-signed certificate; the proxy trusts
  it or skips verification for that target (a proxy setting, documented in
  `deploy/README.md`).

### 4.3 Catalogue endpoint and structured statements (G7)

- Read-only `GET /v1/catalogue/parameters` and `GET
  /v1/catalogue/options`: for each entry its name, kind, value type
  (including enum values and "duration in seconds"), where it is allowed
  and where it has effect, and its Settings section (G8, G10). The UI
  builds pickers and typed inputs from it and holds no lists of its own.
- Statements gain a structured form: the API returns `keyword` (exists),
  and `value` (the argument text) and accepts `{"keyword", "value"}` as
  well as today's `statement` text (both supported; the backend parses).
  The UI never splits or joins statement text (D1).
- Option values: the catalogue gives the type; list types are edited as
  items and sent as the value text the API documents. Claude's call: if
  joining list items is more than "items with `, `", the API accepts the
  items as an array instead.

### 4.4 Impact notes (G8)

- `GET /v1/impact?scope=<kind>&id=<id>` (and for the global scope without
  `id`) answers, for every parameter and option **set or inherited** in
  that scope, a note computed from the catalogue facts (where dhcpd reads
  it, startup-only, no-effect placements) and the current draft (which
  scopes inherit the value, which override it, with names and counts).
  Text is built in the backend from fixed sentence templates; no example
  values, only the draft's own.
- The Interface option "impact notes" (G9) is a Mooring option; the UI
  shows or hides the notes.

### 4.5 Mooring options (G9)

- One settings store (the lifecycle settings table's pattern: version
  ETag, `If-Match`, dry run, history entry, notification, SSE event),
  `GET/PATCH /v1/settings/mooring`. Each tunable has a default; the old
  environment variable, when set, gives the initial value only (Claude's
  call), and the setting takes over once saved.
- First set (API process): session idle and absolute lifetime, drift
  safety-net (on/off, interval), restart wait, ready settle, leases-view
  stale threshold, history / lease-history / audit retention, audit prune
  interval, DNS sweep interval, DNS writes, impact notes, default page
  size, time display.
- Second set (separate processes on ns10: helper timeout, leases debounce
  and safety net) needs the API to hand settings to those processes; it
  comes after the first set (Claude's call).
- `GET /v1/settings/host` lists the host-managed values read-only (listen
  address, data folder, sockets, allowed origins, trusted proxies), never
  secrets.

### 4.6 Deploy progress and live log (G11)

- `POST /v1/deployments` (and restore, restart) answer `202` with the
  operation id at once; the steps and the final result arrive as SSE events
  (`deploy-step`, `deploy-result`) and are readable at `GET
  /v1/deployments/{id}`. The final result is what the call returns today.
- The helper streams **every** dhcpd log line (masked as today's event
  lines), not only recognised ones; SSE event `log-line`; `GET /v1/log`
  pages recent lines. Recognised events keep their own stream.

### 4.7 Provenance, export, instance

- **Provenance (G10):** entity responses carry `last_change: {revision,
  cause, at}` from the history, so the UI can mark "set by hand"
  (cause `reconcile`). To check during 17c whether the history already
  answers this per entity.
- **Export (G12):** `GET /v1/<list>/export?format=csv|conf&<same filters>`
  renders the filtered selection with Mooring's renderer (conf) or as CSV,
  secrets masked, with a header comment naming the draft revision and the
  filter.
- **Instance (G14):** `GET /v1/instance`: `{label, fqdn, fqdn_source,
  resolved_at}`. The FQDN is the PTR of the server's address queried at
  the authoritative server Mooring knows from its zones, resolved at start
  and when zones change, no polling; on failure the label, with the reason.
  Which address is "the server's" is settled in leg 17d's notes (the
  dhcpd `server-identifier` if set, else the address the helper reports).

## 5. Front end

- **Shell (G1):** header (instance FQDN, draft pill with Review and
  Deploy, theme, log out), the alert bands as today, the area bar, the
  page with its tab row. Old pages not yet moved stay reachable from their
  area's tabs during the transition.
- **Shared components** (Claude's call: built once in 17a, used by every
  later leg): `DataTable` (columns, row link, empty state), `Pager`,
  `FilterBar` (Apply, Reset, chips, "not applied", URL sync), `Tabs`
  (route-driven), `StatusChip`, `Card`, `ImpactNote`, `TypedField`
  (from a catalogue type), `DurationInput`.
- **Look:** the prototype's: neutral greys, one blue accent, monospace for
  values, chips for states, light and dark variants via the existing
  tokens in `theme.css` (extended, not replaced). No UI library (the CSP
  and the 2026-12-03 decision stand).
- **URLs** (Claude's call): `/network/reservations`, `/network/reservations/<id>/<tab>`,
  `/config/global`, `/operations/deploy`, `/monitoring/log`,
  `/settings/<section>`; old URLs redirect to the new ones.

## 6. Legs (B; each needs Dan's approval to start, except 17a: Dan's go of 2026-12-12)

| Leg | Backend first | Then UI | Accepted when |
| --- | --- | --- | --- |
| **17a Foundation** | §4.2 (`/api/v1`, allowed origins, trusted proxies); §4.1 page object + filters on reservations, leases, subnets, pools, shared networks | shell (area bar, tab rows, header), shared components, Overview from existing endpoints, Network area lists on the page object with FilterBar/Pager, UI on `/api/v1`, old URLs redirect | API tests for the prefix, origins, proxies and paging; vitest for the components; Playwright through nginx with two hostnames (log in, filter + page reservations, edit, deploy against the local dhcpd container); gate green |
| 17b Entity pages | §4.3 catalogue + structured statements; page object on the remaining lists | tabbed entity pages (reservation, subnet, pool, then DHCP config entities); typed options and statements | Playwright: edit an option and a statement through the typed fields on a host and a subnet |
| 17c Settings | §4.4 impact notes; §4.5 first set; §4.7 provenance; Settings sections in the catalogue | Settings area (DHCP server sections with notes, Other, Mooring options, host-managed) | notes match the draft in tests built from ns10-like fixtures; options persist and take effect |
| 17d Operations and monitoring | §4.6 (202 + steps, raw log); §4.7 instance | Deploy console, Live log, Operations/Monitoring areas, header FQDN | Playwright: deploy with steps and log lines through nginx with a 30 s proxy timeout |
| 17e Export and clean-up | §4.7 export; second set of §4.5 | Export on list pages; remove the old pages; retire `/v1` once `mooring-leases` and docs use `/api/v1` | export matches the renderer; no `/v1` caller left |

## 7. Constraints carried over

- D1–D7 of the frontend design; no business logic in the UI.
- Every subagent on sonnet; briefs per `mooring-brief`; gate green.
- No secrets in git, issues, PRs or output; tests use generated tokens.
- ns10: deploys follow `mooring-deploy`, backup first. Dan gave the go for
  17a's merge and deploy on 2026-12-12; later legs need his go again.

## 8. Left to the builder

- Component internals and file layout under `web/src/lib/components/`.
- Exact filter parameter names per list beyond §4.1's examples.
- Exact sentence templates of the impact notes (17c), reviewed by Dan.
- Whether the Overview needs a summary endpoint or composes existing ones
  (17a composes existing ones; a summary endpoint only if it needs more
  than five calls).

## 9. Amendments

- `2026-12-03-frontend-design.md` §5.2 (look and layout) is replaced by
  §2 and §5 here; the left sidebar becomes the area bar. §5.3 (editing and
  the operation builder) stands.
- Architecture §8.1: the API is also served at `/api/v1` (§4.2).
- The deploy call's single blocking answer (frontend design §5.2 "the API
  answers once") is replaced in 17d by `202` plus events (§4.6).

## 10. Leg 17a rulings (reviewer's questions; Claude's calls while Dan was away)

A reviewer read this document as a builder would. Its questions and the
answers, all **Claude's calls**:

1. **URLs in 17a.** Only pages that move in 17a get new URLs:
   `/network/subnets`, `/network/pools`, `/network/reservations`,
   `/network/leases`, `/network/shared-networks`; detail pages keep their
   current paths until 17b moves them. `/` becomes the Overview (it
   redirected to `/global`). The old list URLs (`/subnets`, `/pools`,
   `/reservations`) redirect to the new ones. Every other page keeps its URL
   until its own leg; existing Playwright specs change only where a moved
   list is visited.
2. **Tabs show only pages that exist.** The area bar shows all six areas;
   each area's tab row lists only pages that exist at that point (17a:
   Settings holds the existing Lifecycle settings page). No placeholders.
3. **Network in 17a:** Subnets, Pools, Reservations, Leases, Shared
   networks (a new read-only list on the existing endpoint; its rows open
   nothing until 17b). Address map stays on the subnet page (17b).
   `GET /v1/leases` without `limit` is unchanged, so the address grid and
   the leases view keep reading the full list; `page` applies to the
   `leases` array only.
4. **Filters and order in 17a.** `q` is a case-insensitive substring match;
   MACs are compared lower-case with `:` separators as stored.
   Reservations: `q` (name, MAC, fixed addresses), `subnet` (id). Leases:
   `q` (address, MAC, client name), `subnet` (id), `state` (the lease's
   binding state). Subnets: `q` (network text). Pools: `q` (range text),
   `subnet` (id). Shared networks: `q` (name). `lifecycle` and `origin` on
   reservations come with 17c (they need lifecycle and provenance data in
   the list). Orders: reservations by subnet network then name; leases by
   address numerically; subnets by network numerically; pools by subnet
   then range start; shared networks by name.
5. **Proxy semantics.** For a peer in `MOORING_TRUSTED_PROXIES`,
   `X-Forwarded-Proto` and `X-Forwarded-Host` replace the request's scheme
   and host **only** in the origin comparison; `X-Forwarded-For` gives the
   audited client address. The cookie's flags do not change.
   `MOORING_ALLOWED_ORIGINS` applies where the origin check applies today
   (cookie-authenticated writes and the login), not to GET or the event
   stream. The two-hostname test runs as a Go e2e test in `deploy/e2e`
   with an nginx service in a separate compose file, driving the API with
   cookies and Origin headers (not Playwright).
6. **`/api/v1` mapping:** a rewrite of the path (and raw path) at the top
   of `ServeHTTP`, before any `/v1` check; so `/api/v1/health` is public
   like `/v1/health`, `leases` tokens may `PUT /api/v1/leases`, limits and
   audit see `/v1/...`. `/api` and `/api/` and unknown `/api/...` paths are
   problem-document 404s, never the SPA.
7. **ns10 in 17a:** only the new image is deployed. `compose.yml` on ns10
   gets no new variables and Pangolin is not touched; both are documented in
   `deploy/README.md` for Dan to switch on.
8. **Overview in 17a:** cards for dhcpd, drift and draft (existing
   stores), open DNS findings and stale hosts (counts from existing
   endpoints), recent deployments (5) and latest DHCP events (5). Subnet
   usage comes with 17b (it needs a per-subnet count the API does not give
   in one call).
