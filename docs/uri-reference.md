# Mooring API: quick URI reference

A cheat sheet of the most useful URIs. The complete, authoritative list is
the OpenAPI document (`GET /api/v1/openapi.json`), which also imports into
Postman. It writes its paths as `/v1/...`; send them to `/api/v1/...`. How to
deploy, restore and reconcile safely is described in
[`deploy/README.md`](../deploy/README.md) §8–§8b.

## Calling the API

Base URL: `https://<host>:<port>/api/v1` (`MOORING_BIND` and `MOORING_PORT`
in the deployment's `.env`). The old bare `/v1` answers 410 `api_moved`.
Every API route except `GET /api/v1/health` and `POST /api/v1/session`
(log in) needs the bearer token, or the session cookie that logging in sets.
With the token header kept in a file (`Authorization: Bearer <token>`,
mode 600):

    curl -k -s -H @$HOME/.mooring-auth https://<host>:<port>/api/v1/drift

The certificate is self-signed: check its fingerprint once, then `-k`, or
pin it (`deploy/README.md` §6).

Path keys: every entity is addressed by its synthetic id,
`<kind>=<uuidv7>`, never by name, address range or network and prefix, e.g.
`host=01900000-0000-7000-8000-000000000001` (likewise `subnet=`, `pool=`,
`shared-network=`, `group=`, `class=`, `key=`, `zone=`, …). Find an id by
listing the collection, e.g. `GET /api/v1/reservations?name=printer`.
`{id}` below stands for one.

## Read-only

| Method | URI | What |
| --- | --- | --- |
| GET | `/api/v1/health` | Liveness (no token) |
| GET | `/api/v1/openapi.json` | The full API description |
| GET | `/api/v1/drift` | Whether the live file still matches the deployed revision |
| GET | `/api/v1/live` | The live file's hash and size, against the draft's base and head |
| GET | `/api/v1/deployments`, `/api/v1/deployments/{id}` | Deployment history; one deployment also with its steps and, while it is open, its operation's id |
| GET | `/api/v1/deployments/{id}/file` | The `dhcpd.conf` a deployment installed, secrets masked |
| GET | `/api/v1/deployments/{id}/diff?against=before\|live` | Line difference to that file, from the one before it or from the live file |
| GET | `/api/v1/operations?kind=&status=` | Operations: batches, DNS records work, change sets, deployments and restores (`kind=deployment`) |
| GET | `/api/v1/operations/{id}` | One operation, with the answers it waits for; of a deployment also its steps, status and the answer that runs |
| GET | `/api/v1/engine` | What DBOS has open and what is left over (`problems`); 503 `engine_unavailable` if DBOS cannot be read |
| GET | `/api/v1/revisions`, `/api/v1/revisions/{id}` | Revision history |
| GET | `/api/v1/history`, `/api/v1/history/{id}` | Change history |
| GET | `/api/v1/leases`, `/api/v1/leases/history`, `/api/v1/leases/{id}` | Current and ended leases |
| GET | `/api/v1/subnets/{id}/grid` | Address grid of a subnet (/22 and smaller) |
| GET | `/api/v1/lifecycle` | Lifecycle state of every reservation |
| GET | `/api/v1/dns`, `/api/v1/dns/findings` | DNS reconciliation status and findings |
| GET | `/api/v1/ddns` | DDNS failure lines in dhcpd's log |
| GET | `/api/v1/log`, `/api/v1/dhcp-events` | Recent dhcpd log lines and DHCP events |
| GET | `/api/v1/events` | Server-sent events stream (drift, deploy steps, log lines) |
| GET | `/api/v1/notifications`, `/api/v1/watches` | Notifications and watches |
| GET | `/api/v1/settings/mooring`, `/api/v1/settings/lifecycle`, `/api/v1/settings/host` | Settings |
| GET | `/api/v1/tokens`, `/api/v1/session` | Tokens (never a hash), and how you are authenticated |

## Configuration contents (read the draft)

Add `?view=deployed` to read what is deployed instead.

| Method | URI |
| --- | --- |
| GET | `/api/v1/global` |
| GET | `/api/v1/subnets`, `/api/v1/subnets/{id}` |
| GET | `/api/v1/pools`, `/api/v1/pools/{id}` |
| GET | `/api/v1/reservations`, `/api/v1/reservations/{id}` |
| GET | `/api/v1/shared-networks`, `/api/v1/shared-networks/{id}`, `/api/v1/shared-networks/{id}/subnets` |
| GET | `/api/v1/groups`, `/api/v1/classes`, `/api/v1/subclasses` |
| GET | `/api/v1/keys`, `/api/v1/zones`, `/api/v1/failover-peers` |
| GET | `/api/v1/option-definitions`, `/api/v1/option-spaces`, `/api/v1/comments` |
| GET | `/api/v1/subnets/{id}/blocks`, `/api/v1/blocks/{id}` (conditionals; other scopes too) |

## Exports

| Method | URI | What |
| --- | --- | --- |
| GET | `/api/v1/export` | The model as JSON, secrets masked |
| GET | `/api/v1/reservations/export?format=conf` | Filtered list as `dhcpd.conf` blocks, or `format=csv` |
| GET | `/api/v1/subnets/export?format=csv` | Likewise for pools, classes, groups, zones, … |
| GET | `/api/v1/leases/export?format=csv` | Leases (CSV only) |

## Site profile (only when `MOORING_PROFILE` is set)

| Method | URI | What |
| --- | --- | --- |
| GET | `/api/v1/profile` | The enabled profile's name |
| GET | `/api/v1/profile/subnets` | Per-subnet ranges kept by the profile |
| GET, PUT, DELETE | `/api/v1/profile/subnets/{id}` | One subnet's ranges |

## The draft (nothing reaches dhcpd until a deployment)

| Method | URI | What |
| --- | --- | --- |
| GET | `/api/v1/draft` | The draft; its `ETag` header is the `If-Match` for draft writes |
| GET | `/api/v1/draft/diff` | Semantic and text diff against the deployed revision |
| POST | `/api/v1/draft/validate` | Render and run `dhcpd -t`; installs nothing |
| POST | `/api/v1/reservations` | Create; other resources likewise, with `If-Match` |
| PATCH, DELETE | `/api/v1/reservations/{id}` | Edit or delete |
| PUT, DELETE | `/api/v1/reservations/{id}/options/{name}` | Set or remove one option |
| POST | `/api/v1/draft/batch` | Up to 1000 edits, all or nothing; `?dry_run=true` stores nothing |
| POST | `/api/v1/draft/batch/check` | Check one staged step with the batch so far |
| POST | `/api/v1/ids` | Draw an id, to create and refer to an entity in one batch |
| POST | `/api/v1/history/{id}/restore` | Bring back a deleted or changed reservation |
| DELETE | `/api/v1/draft` | Discard the draft's changes |

## Mooring's own state (takes effect at once; `dhcpd.conf` untouched)

| Method | URI | What |
| --- | --- | --- |
| POST, DELETE | `/api/v1/session` | Log in, log out |
| POST | `/api/v1/watches` | Create a watch |
| PATCH, DELETE | `/api/v1/watches/{id}` | Change or delete a watch |
| POST | `/api/v1/notifications/read` | Mark all notifications read |

## Changes the live server

These write the live file, restart dhcpd, write DNS or change the deployed
state or the running service's behaviour. Follow `deploy/README.md` and get
the operator's go first.

| Method | URI | What |
| --- | --- | --- |
| POST | `/api/v1/deployments` | Deploy the draft (`If-Match`) |
| POST | `/api/v1/change-sets` | Stage a batch and deploy it as one operation (`If-Match`; the draft must be empty) |
| POST | `/api/v1/deployments/{id}/restore` | Restore an earlier deployment's revision |
| POST | `/api/v1/operations/{id}/resolve` | Answer what needs attention. A change set: `deploy`, `discard` (resets the draft) or `acknowledge`. An interrupted deployment or restore: `finish`, `put_back` (both restart dhcpd) or `acknowledge`. While one waits, writes are 409 `deployment_unresolved` |
| POST | `/api/v1/dhcpd/restart` | Restart dhcpd |
| POST | `/api/v1/reconcile` | Adopt a drifted live file as the new base |
| POST | `/api/v1/live/adopt` | Record a supervised install |
| POST | `/api/v1/import`, `/api/v1/import/live` | Import a configuration (first setup) |
| PUT | `/api/v1/leases` | Replace the lease mirror (the leases service's write) |
| POST | `/api/v1/leases/sync` | Make the leases service read and push now |
| POST | `/api/v1/dns/sweep` | Check every DNS zone now |
| POST | `/api/v1/dns/findings/{id}/remove` | Queue removal of a DNS record |
| PATCH | `/api/v1/settings/mooring` | Service settings, including DNS writes |
| PATCH | `/api/v1/settings/lifecycle` | Stale and delete thresholds; deletion can deploy on its own |
