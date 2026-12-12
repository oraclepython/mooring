# Leg 17a: UI redesign foundation — notes

Status: in progress. Dan's go on 2026-12-12, covering 17a's implementation, merge and deploy to ns10
without a further question (Dan: "Start the implementation automatically. Open PR, merge and
deploy automatically, as I'm stepping away"). Later legs (17b–17e) need his approval.
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) (§4.1, §4.2, §5, §10).
Plan: [`../plans/leg-17a-ui-foundation.md`](../plans/leg-17a-ui-foundation.md). Backlog: B-166.
Branch `leg/17a-ui-foundation` from main f99e8e9.

## 1. Scope

- `/api/v1` root (`/v1` kept as an alias), `MOORING_ALLOWED_ORIGINS`, `MOORING_TRUSTED_PROXIES`;
  `deploy/README.md` "Behind a reverse proxy"; the two variables in `deploy/compose.yml`
  (empty by default: nothing changes on ns10 until Dan sets them).
- Page object, filters and order on reservations, subnets, pools, shared networks, leases.
- New shell: area bar, tab rows, Overview home; shared components (DataTable, Pager,
  FilterBar with Apply/Reset, Tabs, StatusChip, Card); the UI calls `/api/v1`.
- Network area lists on the page object; old list URLs redirect.

## 2. Rulings (Claude's calls; Dan away)

- The design's §10 answers apply (URLs, tabs only for existing pages, filters and orders,
  proxy semantics, ns10 untouched apart from the image).
- The e2e proxy is an in-test Go reverse proxy, not nginx (same behaviour that matters:
  Host rewrite, forwarded headers, two hostnames; no new image).
- Settings area in 17a holds only the existing Lifecycle page (highlighted as Monitoring).
- Leases list shows no per-row state chip: the API gives none and deriving it from `ends`
  would be UI logic (D1); the `state` filter does the work in the backend.
- The client address from `X-Forwarded-For` is used where Mooring records an address today
  (the aggregated 401 audit); audit rows carry no address.

## 3. Results

Commits 33df700 (api root, origins, proxies), 4ebc6a9 (page object), 81b08a1 (shell,
components, Overview), 96ae69d (Network lists; Keys and Zones on separate pages), 8490cf0
(compose variables, proxy e2e, Playwright), cbea67c (review fixes). Gate green; e2e
`TestEndToEndProxy` and `TestEndToEndWebUI` (Playwright, 5 specs) pass against the local
dhcpd container. Seven sonnet dispatches (five tasks, the builder check, the review), no opus.

Whole-branch review (sonnet): no blockers; two should-fix items fixed in cbea67c (an encoded
`/api%2Fv1` left `RawPath` disagreeing with the path auth saw; the Overview counted DNS
findings in the browser, now it shows the API's five newest). Also added: an end-to-end test
that a forged `X-Forwarded-Host` from an untrusted peer cannot pass the CSRF check, and the
list page drops answers to superseded queries. Remaining minors are in B-167.

Behaviour change for API clients: the five Network lists are now always in the backend's
documented order (by address or name), also without `limit`; keys and `page` are additive.

Deviations from the briefs: `goto(..., { reset: false })` (SvelteKit 3 has no
`keepFocus`/`noScroll`); FilterBar's empty select option reads "All"; the e2e proxy test
attaches the Secure session cookie by hand because its proxy listens on plain http.
