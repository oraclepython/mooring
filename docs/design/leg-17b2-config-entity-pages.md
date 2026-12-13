# Leg 17b2: DHCP config entity pages — notes

Status: **done**: merged 2026-12-12 (PR #80, main 22c41d6) and deployed to ns10 the same night.
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) (§2 G2, G4, G5,
G7; §5; §6 row 17b). Split from 17b: [`leg-17b-entity-pages.md`](leg-17b-entity-pages.md) §1.
Plan: [`../plans/leg-17b2-config-entity-pages.md`](../plans/leg-17b2-config-entity-pages.md).
Backlog: B-166. Branch `leg/17b2-config-entity-pages` from main e936446.

## 1. Scope

The DHCP config area of G2 as tabbed entity pages (G4) on 17b's typed editors:

- **New screens** (no page today): Groups, Classes with their subclasses, Failover peers
  (list, entity page, create), and the Shared-network entity page (the list exists since 17a).
- **Moved under `/config/…` with tabs:** Option definitions and option spaces, Keys, Zones.
- The DHCP config area tabs become G2's: Global · Classes · Groups · Option definitions ·
  Keys · Zones · Failover peers, plus Comments (kept until 17e).

The API for all of these exists (CRUD, options, statements, blocks, history by entity id,
paged lists with `q` since 17b). One small backend addition is needed (ruling 1).

Out of scope: blocks editing (B-168); moving the reservation, subnet and pool pages onto the
new shell component (ruling 2, backlog); the other B-169 minors.

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **Group members with ids.** `GET /v1/groups/{id}` lists its hosts by name, subnets by
   key, shared networks by name and groups by id, so the UI cannot link them without
   matching names (D1; names never in URIs). The group resource gains
   `members: [{kind: host|subnet|shared-network|group, id, name}]` in body order; the four
   existing arrays stay. Read-only: membership changes through `PATCH` as today.
2. **One entity-page shell.** The three 17b pages repeat ~200 lines of plumbing each (load,
   `PATCH` with the draft ETag, delete with confirm, write answer, step state, tabs). Six
   more kinds would copy it six times. 17b2 builds `EntityPage.svelte` (props: the resource
   path, the GET/PATCH/DELETE calls, the tab list, where a delete goes; slots per tab) and
   uses it for every new page. The 17b pages keep their code; moving them is a backlog
   entry, not this leg.
3. **Write answer per tab.** On the new pages the write answer (effects, warnings) shows on
   the tab where the write was made and clears when the tab changes (closes, for these pages,
   the last B-169 minor).
4. **URLs and tabs** (old URLs redirect, keeping `?edit=` through `canonicalForm`):

   | Entity | URL | Tabs |
   | --- | --- | --- |
   | Group | `/config/groups/<id>/<tab>` | General · Members · Options · Statements · Blocks · Other · History |
   | Class | `/config/classes/<id>/<tab>` | General · Subclasses · Options · Statements · Blocks · Other · History |
   | Subclass | `/config/subclasses/<id>/<tab>` | General · Options · Statements · Blocks · Other · History |
   | Failover peer | `/config/failover-peers/<id>/<tab>` | General · History |
   | Shared network | `/network/shared-networks/<id>/<tab>` | General · Subnets · Options · Statements · Blocks · Other · History |
   | Option definition | `/config/option-defs/<id>/<tab>` | General · History |
   | Option space | `/config/option-spaces/<id>/<tab>` | General · Definitions · History |
   | Key | `/config/keys/<id>/<tab>` | General · History |
   | Zone | `/config/zones/<id>/<tab>` | General · History |

   `…/new` creates; a subclass is created from its class's Subclasses tab
   (`/config/subclasses/new?class=<id>`). Subclass pages highlight the Classes area tab,
   option spaces the Option definitions tab. Old `/keys…`, `/zones…`, `/option-defs…`
   (including `/option-defs/spaces/…`) redirect.
5. **Other tab** lists the GET's `other` items read-only (as Global's, 17b ruling 13); it
   shows "None" when empty rather than disappearing, so the tab row is stable.
6. **Class General** shows name and keyword; the match expression (`match if`, `match`,
   `spawn with`) is a statement and is edited on the Statements tab as text (17b ruling 12).
7. **Failover peer** statements are its whole configuration and the catalogue has no
   failover-peer scope, so General edits them as text lines through `PATCH statements`
   (no typed picker). Peers have no options and no blocks.
8. **Lists** use `ListPage` with `q` (name) and the page object, like the Network lists;
   classes show keyword and subclass count, groups member count, peers name only, option
   definitions space, code and format.

## 3. Results

| Task | Commits | What |
| --- | --- | --- |
| 1 | 32ed21f | group `members: [{kind, id, name}]`, read-only |
| 2 | 5a07a0d | `EntityPage`, `OtherItems`, `entityCall` (the one untyped API call site) |
| 3 | 41eb9a5 | `NewEntity`, `GroupForm`, group list / new / tabbed page |
| 4 | 5be6676 | class and subclass pages; `EntityPage` crumb gets the entity |
| 5 | edd6875 | shared-network entity page; failover-peer list / new / tabbed page |
| 6a | 622fc44, 18f6c7e | `GET /v1/option-definitions?space=<id>` (400 on a malformed or other-kind id) |
| 6b | ba956ab | option definitions and spaces, keys, zones under `/config`; old URLs redirect (307, query kept); `canonicalForm`, `entityRoute` for every kind; area tabs in G2 order |
| 7 | f2f525f | acceptance spec `e2e/config.spec.ts`; shared e2e helpers |
| 8 | 9c45d4f | review fixes: `EntityPage` starts fresh on an id change (keyed, state reset, stale loads dropped); peer row errors on the right row; peer create hint; batch-only entities show their queued form |

Merged 2026-12-12 (PR #80, main 22c41d6) and deployed to ns10 on Dan's go (README §11; backup
`data.bak-4bbb93d`, `.env.4bbb93d`; images api `bd695024…`, helper `ec70eda8…`, leases `5f2373e2…`;
drift false, latest deployment unchanged).

Checks: gate green after every task; web vitest 528; `TestEndToEndWebUI` green (7 specs passed,
2 skipped). Whole-branch review (sonnet): 0 Critical, 1 Important (fixed), 8 Minor.

## 4. Notes for later legs

- The API refuses a lone failover peer (`S-peer-unused`) and an empty shared network
  (`S-sharednet-empty`): they are created through the batch with the pool or subnet that uses
  them; the forms say so.
- The 17b pages (reservation, subnet, pool) still carry their own plumbing; moving them onto
  `EntityPage` is backlog work.
- Deferred minors (backlog at the checkpoint): write answer stamped with the tab at completion;
  no stale guard on writes after an id change; tab hrefs use the raw id; options/statements
  tabs need a `scope`; `NewEntity` casts the `POST /v1/ids` body; class link twice on a
  subclass's General; `ListPage` gained an `intro` snippet; test gaps (confirm cancel,
  missing ETag, option and statement writes on the shell).

## 5. Decision log

1. Leg notes, 2026-12-12, Dan: "start 17b2"; plan written.
2. Plan, 2026-12-12, Dan: "approved, proceed".
3. Task 1, 2026-12-12, Claude: `EntityPage` calls the API through one untyped helper (a generic shell cannot use literal paths).
4. Task 6, 2026-12-12, Claude: split into 6a (`?space=` on option definitions, G5: the backend filters) and 6b (web).
5. Task 7, 2026-12-12, Claude: the e2e queues the failover peer in the batch (the API refuses an unused peer).
6. Review fixes, 2026-12-12, Claude: batch-only entities show their queued form (peers and shared networks can only be created through the batch).
7. Merge and deploy, 2026-12-12, Dan: "when done with the current leg work, open pr, merge and deploy".
