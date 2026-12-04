# Entity ids: every entity has a synthetic primary key

Status: **approved by Dan 2026-12-04** ("continue" after D-8). Branch `design/entity-ids`.
Decisions marked **(Dan)** were made by Dan in the 2026-12-04 session;
everything marked **(Claude's call)** is a proposal open to correction.

## 1. Intent

Dan's master rule **(Dan)**: *any and all entities are identified by a
synthetic primary key.* A name is an ordinary, editable field, never the
identity.

Why it matters now: today every entity is addressed by its name or natural
key (`/v1/reservations/{host}`, `/v1/subnets/{net}`, …). A batch that renames
a reservation and then changes its options fails, because the option step
still names the host by its old name: the batch rules follow renames
for refusals, but each step runs on its own URL, so the second step answers
404. Identity by name also makes a host's history hard to follow across
renames (the only link is `draft_changes.renames`).

Success: in one batch Dan renames `dcasusz790ewifi`, changes its
`ddns-hostname`, its `host-name` option and its fixed address, and the batch
tests and stages; every step names the reservation by the same id.

## 2. Goals, non-goals, anti-goals

Goals
- Every entity with a block in `dhcpd.conf` and every top-level declaration
  has a stable id: created once, never changed, never reused.
- The API addresses entities only by id; the web UI follows.
- Ids survive import, reconcile, rollback, restore and hand edits of the file
  that keep the tracking comment.
- A batch can create an entity and change it in later steps.

Non-goals
- Options and statements inside an entity keep being addressed by their name
  within it (`…/{id}/options/{name}`): an option's name is its type and
  cannot be renamed **(Claude's call, offered to Dan, not contradicted)**.
- Leases (dhcpd.leases) get no ids.
- The `elsif`/`else`/`case`/`default` branches of a block get no id of their
  own; they stay addressed by position inside their block (as today).

Anti-goals (failure even if it "works")
- An id that silently changes, or two entities sharing one id.
- A hand edit that loses identity without telling Dan (silent-failure rule).
- Business logic in the web page (D1): the page never makes ids.
- Ids leaking into anything dhcpd interprets.

## 3. Decisions (Dan, 2026-12-04)

| # | Decision |
| --- | --- |
| D-1 | Every entity is identified by a synthetic primary key (master rule). |
| D-2 | Ids live in Mooring's database (the model JSON of each revision). |
| D-3 | In `dhcpd.conf`, every block with braces carries a tracking comment inside its braces holding its id, introduced by a fixed marker that says the comment is Mooring's. |
| D-4 | A new entity's id comes from a server endpoint that hands out a provisional id; the create uses it, later steps use it. The page makes no ids. |
| D-5 | Ids are unique across all entities, and carry their kind, so the server resolves id → kind (and kind → ids) to check the order of a batch's changes. |
| D-6 | Id form `<kind>=<unique part>`, the unique part with dashes: `host=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77`. |
| D-7 | The `mooring-id` comment is always the first comment inside the block's braces, and nowhere else. |
| D-8 | The global scope has no id: it stays `/v1/global`, and `parent: "global"` stays a fixed word. Its options and statements are addressed by name, as in every entity. |

## 4. Approaches considered

**Where the id lives.** (A) only in the database, matched by name on
import/reconcile; (B) also in the file as a comment. Dan chose the database
as the home of the id, with the file carrying a tracking comment as well
(D-2, D-3): identity then survives a hand rename, and the database stays the
source of truth.

**Ids for entities created inside a batch.** (A) the page makes the id;
(B) later steps refer back to the create step (`$step1`); (C) a server
endpoint hands out ids. (A) puts logic in the page (D1); (B) makes queued
steps no longer stand-alone requests, which breaks reopening a step through
its form (#17). Dan chose (C) (D-4).

**Kind of an id.** Recording each handed-out id with its kind in a table, or
writing the kind into the id. Recording needs storage and an expiry, and adds
a failure (a queued batch refused because its ids expired). The kind in the
id is stateless and resolvable at once (D-5, D-6).

**Separator.** `_` rejected (Dan: no mix of underscores and dashes); `|` must
be percent-encoded everywhere; `:` and `=` are both legal in a URL path but
encoded by `encodeURIComponent`; `~` and `.` are never encoded. Dan chose `=`
(D-6); tested: Go routing returns `host=01a2…` intact from both the raw and
the `%3D` spelling, and `?id=host=01a2…` parses to the whole id.

## 5. Design

### 5.1 The id

- Form: `<kind>=<uuid>`, where `<uuid>` is a lower-case UUIDv7
  (`8-4-4-4-12` hex, the generator revisions already use,
  `internal/store/sqlite.go:493`). Regex:
  `^(<kind alternation>)=[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`.
- Kinds and their families **(Claude's call on the list; D-3 decides which
  carry a comment)**:

  | Kind | Entity | Braces in the file (carries the comment) |
  | --- | --- | --- |
  | `host` | reservation | yes |
  | `subnet` | subnet | yes |
  | `pool` | pool | yes |
  | `shared-network` | shared network | yes |
  | `group` | group (named or anonymous) | yes |
  | `class` | class, vendor-class, user-class | yes |
  | `subclass` | subclass | only in block form; the one-line form (`subclass "c" data;`) has none |
  | `key` | TSIG key | yes |
  | `zone` | DDNS zone | yes |
  | `failover-peer` | failover peer | yes |
  | `if`, `switch`, `on` | conditional and event blocks | yes: `if` in its own body (the braces right after `if (…)`), never in `elsif`/`else`; `switch` first inside the switch braces, before the first `case`; `on` inside its braces |
  | `define` | define | only when it has a body in braces |
  | `option-space` | option space | no |
  | `option-def` | option definition | no |

- Unique across all kinds: the uuid part alone never repeats in a model.
- The kind never changes. An entity's id never changes; a deleted entity's
  id is never reused in that model's history.
- The existing Mooring ids (`g-` + 8 hex for groups, `b-` + 8 hex for
  blocks, `internal/conf/model/mooringid.go`) are replaced by this form
  (5.6 maps them).

### 5.2 Storage

- Every entity struct in `internal/conf/model` gains (or keeps) an `ID`
  field, stored in the model JSON; `ModelVersion` becomes 3.
- The id is Mooring's own: the semantic diff ignores it (extend
  `MooringOnly`), so drift and "rendered equal" are unaffected by ids.
- No new table. Revisions stay append-only.

### 5.3 The tracking comment

- Exact form, the first line inside the block's braces, indented like the
  block's body:

  ```
  host dcasusz790ewifi {
    # mooring-id: host=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77
    hardware ethernet d4:f5:ef:00:00:01;
  }
  ```

  Marker: `mooring-id:` **(Claude's call on the word)**.
- **Placement rule (D-7):** the marker is the first comment inside the
  block's braces: the first line after `{`, before any ordinary comment and
  any item. It appears nowhere else. Import accepts a comment line matching
  `^#\s*mooring-id:\s*(\S+)\s*$` as the block's id **only** in that place;
  a marker line anywhere else is misplaced (5.4). A block whose first line
  inside the braces is an ordinary comment and whose marker comes after it
  has a misplaced marker; the renderer always writes the marker first, so
  ordinary comments follow it.
- The renderer writes it for every entity whose rendered form has braces
  (5.1 table). It is not an ordinary comment: it is not in the entity's
  `Comments`, not listed by `GET /v1/comments`, and a comment write whose
  text matches the marker is refused (400 `reserved_comment`).
- dhcpd ignores comments, so the file's meaning is unchanged.
- The first deployment after this ships changes every block (one added line
  each). It is a normal deployment: shown as a diff, behind Dan's go.

### 5.4 Identity on import, reconcile, adopt and restore

For each block read from a file, in file order:

1. **Marker in first place and valid** (the first comment inside the
   braces, D-7; well-formed, kind matches the block, not
   used by an earlier block of this file): the block takes that id, whether
   or not the base knows it (an id from an earlier revision, e.g. after a
   manual restore, is adopted).
2. **No marker**: match an entity of the base of the same kind, under the
   same parent, by natural key (host name; subnet network and netmask; pool
   range; shared network, group, class, key, zone, failover peer, option
   space and definition by name; subclass by class and data). An unnamed
   item (anonymous group, `if`/`switch`/`on`) matches by content, then by
   position, as `CarryIDs` does today. An entity already claimed by a
   marker elsewhere in the file is not matched again.
3. Otherwise: a new id.

Changes made through Mooring never lose an id (the id is in the model, the
natural key is just a field). Identity can only be lost by a hand edit that
both removes the marker and changes the natural key (a hand-edited range,
netmask, name or data): that block gets a new id and is reported `new`,
with the base entity reported removed. Step 2 for unnamed items generalises
today's `CarryIDs` (content, then position) unchanged
**(Claude's call)**.

Reported, never silent (warnings on the import/reconcile/drift answer;
check codes **(Claude's call)**):

| Case | Outcome | Warning |
| --- | --- | --- |
| Marker malformed, or kind differs from the block | treated as absent (step 2) | `W-id-malformed` |
| Same marker id on two blocks (a copied block) | the first keeps it, the later gets step 2/3 | `W-id-duplicate` |
| Block without marker | step 2/3 | `W-id-missing` (count + list) |
| Marker not the first comment inside its block's braces (later in the block, or outside any block) | ignored for identity (step 2/3 for its block), dropped; the next render writes it back in its place | `W-id-misplaced` |

The reconcile answer lists each block's identity outcome: `kept` (marker),
`matched` (natural key), `new`. The first import of a file without markers
reports all blocks `new` and no warnings.

Drift stays semantic: a missing or misplaced marker is not drift. `GET
/v1/drift` reports `W-id-missing`/`W-id-misplaced` as warnings; the next
deployment rewrites the markers.

The render self-check (render → re-import → compare) now also checks that
the re-import recovers every id from its marker.

### 5.5 API

- **Id endpoint (D-4).** `POST /v1/ids` with `{"kind": "host"}` → 200
  `{"id": "host=…"}`. Stateless: nothing is recorded, nothing expires.
  Unknown kind → 400 `invalid_kind`. Needs a session or token like any
  write; no `If-Match` (it changes nothing).
- **Paths.** Every family is addressed by id, flat:
  `/v1/reservations/{id}`, `/v1/subnets/{id}`, `/v1/pools/{id}`,
  `/v1/shared-networks/{id}`, `/v1/groups/{id}`, `/v1/classes/{id}`,
  `/v1/subclasses/{id}`, `/v1/keys/{id}`, `/v1/zones/{id}`,
  `/v1/failover-peers/{id}`, `/v1/option-spaces/{id}`,
  `/v1/option-definitions/{id}`, `/v1/blocks/{id}` (all block kinds), with
  `…/{id}/options/{name}`, `…/{id}/statements`, `…/{id}/blocks` as today.
  Nested paths (`/v1/subnets/{net}/pools/{range}`,
  `/v1/classes/{name}/subclasses/{data}`) go: the parent is a body field.
  `/v1/global` stays (one global scope). `/v1/profile/subnets/{id}` uses the
  subnet id. The old name-keyed paths are removed, not kept as aliases
  **(Claude's call, offered to Dan, not contradicted)**.
- A request on a removed name-keyed path matches the id route and answers
  400 `invalid_id` (e.g. `/v1/reservations/dcasus`), which tells an old
  client what changed.
- **Path id checks**, in this order: malformed → 400 `invalid_id`; kind not
  this family's → 400 `wrong_kind`; unknown → 404.
- **Answers** carry `id` (read-only) on every entity and in every list.
  Lists accept `?name=` (exact) to look an entity up by name.
- **Create** (`POST /v1/<family>`): body may carry `id`. Malformed → 400
  `invalid_id`; wrong kind → 400 `wrong_kind`; its uuid part already used by
  any entity of any kind in the draft or the base → 409 `id_taken`
  **(Claude's call: older history is not searched; UUIDv7 generation makes
  reuse practically impossible)**. Absent → the server assigns one (a single Apply
  needs no id endpoint call). The answer and `Location` carry the id.
- **References between entities** use ids in the API: `parent` (`"global"`
  or a subnet, shared network or group id), a pool's subnet, a subclass's
  class, a zone's `key`, a pool's `failover peer`, permit lists
  (`allow/deny members of "class"`). **(Claude's call, revised while planning 13a)**
  The model keeps the names dhcpd needs (a dangling or forward reference
  must still round-trip as written); the API translates ids to names on
  write and names to ids on read, and a rename of a key, class or failover
  peer rewrites every structural reference to it in the same change, listed
  in the effects.
  Names inside expressions (e.g. a string compared in `if`) are data, not
  references, and are never rewritten.
- **Findings and effects** carry the entity's `id` beside today's readable
  subject (`Global/Host(dcasus)#0`), so the UI can link to it.
- **Comments.** A comment's anchor names its owner by id instead of by
  name path **(Claude's call)**; comment ids are unchanged. Anchors are
  computed from the model on each read (comments live in the model JSON),
  so no stored rows migrate.

### 5.6 Old revisions (model version 2 and earlier)

Revisions are immutable, so old model JSON decodes with derived ids, the
same on every decode (the pattern `mooringid.go` already uses):

- A named entity: `<kind>=` + a UUID built from SHA-256 of
  `kind | parent's derived id | natural key` (version nibble 8, RFC 9562
  custom). An unnamed one: from its anchor path, as today.
- An existing `g-`/`b-` id: a UUID built from SHA-256 of that id, so old
  references stay consistent.
- The first revision written after the upgrade stores these ids (v3) and
  keeps them; new entities get UUIDv7s.
- Rolling back to an old revision decodes the same derived ids, so an
  entity unchanged since keeps its id across the rollback.
- The site profile (`Model.Profiles`, keyed by subnet network today) is
  re-keyed by subnet id in the same upgrade.
- `draft_changes` rows keep their old `path` text: it is history shown as
  written, never resolved again.

### 5.7 Batches

Each step's ids resolve to kinds without a lookup (D-5). Before anything
runs (dry run, stage, and a single Apply):

- **Wrong kind**: an id whose kind is not the path's family → refused on
  that step (400 `wrong_kind`).
- **Order**: a step that uses an id the draft does not hold, when a later
  step creates it → refused on that step: `host=… is created at step 3;
  move this step after it` (`created_later`).
- **Created twice**: a second create of one id → `id_taken` on the second.
- **Use after delete**: as today's batch rules, keyed by id.
- Rename-following (`renames` map, `leftBy`) is no longer needed for
  identity; a rename is a field change. `draft_changes.renames` stays only
  for history of rows written before.
- The dry-run and batch answers gain `entities`: per id, its kind, the
  steps touching it, and the step creating or deleting it (kind → ids
  grouping for the batch page).
- A dry run consumes nothing: the same batch tested twice gives the same
  answer.

### 5.8 Web UI

- Routes use ids: `/reservations/host=…`, and so on; lists show names and
  link by id.
- Ids go into URLs unencoded (their characters are letters, digits, `-`,
  `=`); a helper refuses anything outside that set rather than encoding it.
- **Add to batch on a create form** first calls `POST /v1/ids` for the
  kind and queues the create with that id; the page then opens the new
  entity's page (by id) so further steps can be queued against it before
  staging. **Apply to draft** sends no id.
- Step editing through the original form (#17) is unchanged; forms are
  addressed by id.
- Queued batches from before the upgrade name entities the old way: the
  queue's storage key is versioned (`mooring-batch-v2`); an old queue is
  shown once as "from an earlier version, not usable" with its steps listed
  for re-entry, then dropped **(Claude's call)**.

### 5.9 Upgrade on ns10

1. Back up the data folder (as every upgrade).
2. Upgrade: old revisions decode with derived ids; the draft's next write
   stores v3.
3. The first deployment afterwards adds one marker line to every block:
   Dan sees the diff and gives the go. Until then, drift reports
   `W-id-missing` for every block (expected, explained in the README).

## 6. Silent-failure check

| Could fail silently | Covered by |
| --- | --- |
| A hand edit drops or corrupts a marker | `W-id-missing` / `W-id-malformed` on drift and reconcile |
| A copied block brings a duplicate id | `W-id-duplicate`; the copy gets its own id |
| A batch step runs before its entity exists | `created_later`, refused before anything runs |
| An id of one kind used in another family | `wrong_kind` |
| A marker moved out of first place, or outside a block | `W-id-misplaced`, ignored and dropped; rewritten in place at the next deployment |
| Renaming a referenced key/class/peer leaves the file broken | references follow the id (5.5) |

## 7. Proposed legs (Claude's call)

Before 9b, since 9b's pairs and grid build on reservations:

- **13a — model and file:** ids in the model (v3, derived ids for old
  revisions, `g-`/`b-` mapping), marker render and import, identity rules (5.4), warnings, self-check;
  the pinned-dhcpd gate runs on renders carrying markers. No API change
  yet, and nothing deployed: 13a's markers reach ns10 only with 13c, behind
  Dan's go.
- **13b — API:** `POST /v1/ids`, id paths for every family, create with id,
  references by id with rename cascade, profile re-keyed by subnet id,
  identity outcomes and `W-id-*` on the import/reconcile/drift answers,
  `reserved_comment`, findings with ids, comments anchored by id, batch checks
  (5.7), OpenAPI, e2e.
- **13c — web UI:** routes and links by id, create via the id endpoint,
  versioned queue, e2e; deploy to ns10 behind Dan's go per step.

## 8. Left to the builder

- Exact Go names, the kind table's place in code, and how `CarryIDs` is
  generalised.
- Error message wording, as long as codes and the step named are as above.
- Test fixtures (example ids, never real host names or MACs).
