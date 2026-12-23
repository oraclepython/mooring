# Mooring API: quick URI reference

A cheat sheet of the most useful URIs. The complete, authoritative list is
the OpenAPI document (`GET /v1/openapi.json`), which also imports into
Postman. How to deploy, restore and reconcile safely is described in
[`deploy/README.md`](../deploy/README.md) §8–§8b.

## Calling the API

Base URL: `https://<host>:<port>` (`MOORING_BIND` and `MOORING_PORT` in the
deployment's `.env`). Every route except `/v1/health` needs the bearer
token, so a plain browser cannot call them; use curl or Postman. With the
token header kept in a file (`Authorization: Bearer <token>`, mode 600):

    curl -k -s -H @$HOME/.mooring-auth https://<host>:<port>/v1/drift

The certificate is self-signed: check its fingerprint once, then `-k`, or
pin it (`deploy/README.md` §6).

Path keys:

- Subnets: `<network>_<prefix>`, e.g. `192.0.2.0_24`.
- Pools: their range, as the pool listing shows it.
- Reservations: the host declaration's name.

## Read-only

| Method | URI | What |
| --- | --- | --- |
| GET | `/v1/health` | Liveness (no token) |
| GET | `/v1/openapi.json` | The full API description |
| GET | `/v1/live` | The live `dhcpd.conf` compared with the deployed revision |
| GET | `/v1/drift` | Whether the live file still matches the deployed revision |
| GET | `/v1/ddns` | DDNS update failures since the last restart |
| GET | `/v1/deployments` | Deployment history |
| GET | `/v1/deployments/{id}` | One deployment |
| GET | `/v1/revisions` | Revision history |
| GET | `/v1/revisions/{id}` | One revision |
| GET | `/v1/export` | The draft rendered as `dhcpd.conf` text |

## Configuration contents (read the draft)

| Method | URI |
| --- | --- |
| GET | `/v1/global` |
| GET | `/v1/subnets`, `/v1/subnets/192.0.2.0_24` |
| GET | `/v1/subnets/192.0.2.0_24/pools`, `/v1/subnets/192.0.2.0_24/pools/{range}` |
| GET | `/v1/reservations`, `/v1/reservations/{host}` |
| GET | `/v1/shared-networks`, `/v1/shared-networks/{name}`, `/v1/shared-networks/{name}/subnets` |
| GET | `/v1/groups`, `/v1/classes`, `/v1/keys`, `/v1/zones`, `/v1/failover-peers` |
| GET | `/v1/option-definitions`, `/v1/option-spaces`, `/v1/comments` |
| GET | `/v1/{resource}/{key}/blocks`, `/v1/blocks/{id}` (conditionals and event blocks) |

## Site profile (only when `MOORING_PROFILE` is set)

| Method | URI | What |
| --- | --- | --- |
| GET | `/v1/profile` | The enabled profile's name (404 `no_profile` without one) |
| GET | `/v1/profile/subnets` | Per-subnet ranges kept by the profile |
| GET, PUT, DELETE | `/v1/profile/subnets/192.0.2.0_24` | One subnet's ranges (`static_range`, `reservation_range`) |

## The draft (nothing reaches dhcpd until a deployment)

| Method | URI | What |
| --- | --- | --- |
| GET | `/v1/draft` | The draft; its `ETag` header is the `If-Match` for every write |
| GET | `/v1/draft/diff` | Semantic and text diff against the deployed revision |
| POST | `/v1/draft/validate` | Render and run `dhcpd -t`; installs nothing |
| POST, PATCH, PUT, DELETE | the resources above | Edits, each with `If-Match: <etag>` |
| POST | `/v1/draft/batch` | Several edits, all or nothing |
| DELETE | `/v1/draft` | Discard the draft's changes |

## Changes the live server

These write the live file, restart dhcpd or change the deployed state.
Follow `deploy/README.md` and get the operator's go first.

| Method | URI | What |
| --- | --- | --- |
| POST | `/v1/deployments` | Deploy the draft (`If-Match`); record-only when the rendering is unchanged |
| POST | `/v1/deployments/{id}/restore` | Restore an earlier deployment's revision |
| POST | `/v1/reconcile` | Adopt a drifted live file as a revision |
| POST | `/v1/live/adopt` | Adopt a supervised install |
| POST | `/v1/import`, `/v1/import/live` | Import a configuration (first setup) |
