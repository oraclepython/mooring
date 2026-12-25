---
name: mooring-api
description: Use when reading or changing ns10's DHCP settings through the Mooring API — reservations (hosts, fixed addresses, MACs), subnets, pools, ranges, options, classes, keys, zones, the draft, diff, validate, deployments, drift, leases or the address grid — instead of writing ad-hoc curl, python or jq scripts.
---

# Mooring API on ns10

One client, `moor.sh`, next to this file; run it as
`bash .claude/skills/mooring-api/moor.sh …` from the repo root (below:
`moor`). It knows the URL (`https://ns10.apps.homelab.org:18443`), sends
`~/.mooring-auth` as a header file, enforces the TLS pin in
`~/.mooring-pin`, fills in `If-Match` on every write, prints
`moor: METHOD path -> status etag=… location=…` on stderr and the JSON
body on stdout. Exit 1 on HTTP ≥ 400.

Every task is a sequence of `moor` calls, `jq` on their output and, for
many steps, one JSON body. If you need something the client can't do, add it
to `moor.sh` and commit it. Don't write a one-off script for it.

```
moor GET  <path>                       moor spec <path-regex> [method]
moor POST|PUT|PATCH|DELETE <path> [json | @file | -]
moor host <name>                       moor etag
echo '<json>' | moor POST <path> -      (body on stdin: no temp files)
moor --go POST /v1/deployments          (gated routes, below)
```

`moor` sends every request to `/api/v1/...`; paths are written as route names (`/v1/...`). A bare `/v1` URL answers 410 `api_moved` since leg 17e.

## Rules

- **Never** cat, grep or print `~/.mooring-auth`, and never print key
  secrets. The API masks secrets as `[REDACTED]`, and that string is
  refused in a write.
- **Draft writes** (everything except the gated routes) change only
  Mooring's draft. Make them when Dan asked for that change. Before the
  first write, `moor GET /v1/draft`: if `changes` is not empty, the draft
  holds work you didn't make, so tell Dan before you add to it or reset it
  (`DELETE /v1/draft`).
- **Not draft writes:** watches (`/v1/watches`), marking notifications read
  and `POST /v1/leases/sync` act at once in Mooring. They are not gated; make
  them only when Dan asked.
- **Gated routes need Dan's go for that step, in this conversation:**
  `POST /v1/deployments`, `…/restore`, `/v1/change-sets` (stages and
  deploys), `/v1/operations/{id}/resolve`, `/v1/reconcile`, `/v1/live/adopt`,
  `/v1/import[/live]`, `PUT /v1/leases`, `POST /v1/dhcpd/restart`, `POST /v1/deployments/cleanup`,
  `POST /v1/preserved/<id>/restore`, `DELETE /v1/preserved/<id>`
  (`POST /v1/preserved` is not gated: it changes nothing live),
  `POST /v1/dns/sweep`, `POST /v1/dns/findings/<id>/remove` and
  `PATCH /v1/settings/mooring` or `…/lifecycle` (not gated with
  `?dry_run=true`). A write with `%` in its path is gated too. `moor`
  refuses them without `--go`. Ask "Go to deploy draft <head> to ns10?" and
  wait for the answer. For rollback, reconcile and recovery, use the
  `mooring-deploy` skill.
- **Ids, not names, in paths** (`host=<uuid>`, `subnet=<uuid>`,
  `pool=<uuid>`, …). To get an id, list the collection and pick with `jq`.
- Don't guess a body. Run `moor spec` for the route (the regex matches the
  spec's path templates, e.g. `moor spec '^/v1/reservations/\{id\}/options' put`) and read its
  `description`, `body` and `responses`. The spec (`internal/api/openapi.json`)
  is the source of truth for what the API accepts.

## Standard change

1. `moor GET /v1/draft`: check that the draft is empty, or that you know
   what its changes are.
2. Make the change: one write, or several related writes together in
   `POST /v1/draft/batch`, which is atomic. Try a batch first with
   `?dry_run=true`. That runs every check, including `dhcpd -t`, and
   stores nothing. Its answer has `test.ok`, `results[]` (one per
   operation), `effects` and `diff` (`semantic`, `text`), the same diff
   `GET /v1/draft/diff` gives later. Show Dan that diff.
3. Read `warnings` and `effects` in the answer. Warnings don't refuse a
   write. Site checks (`ns10-C2`, …) also list other hosts, so report the
   ones whose `id` you touched. A 4xx is a `Problem`: read
   its `errors[].code`/`path` and `findings[].check`, fix the cause and send
   it again. Don't retry the same request unchanged.
4. `moor GET /v1/draft/diff`: check that the semantic diff is exactly the
   change you meant.
5. `moor POST /v1/draft/validate`: it must answer `"ok": true`.
6. Report the diff to Dan and ask for the go. Then run
   `moor --go POST /v1/deployments`, and afterwards check
   `moor GET /v1/drift` (`drift:false`, `dhcpd.state:"loaded"`).

## Quick reference

| Want | Call |
| --- | --- |
| Find a host | `moor host <name> \| jq -r '.reservations[0].id'` (`GET /v1/reservations?name=`) |
| All hosts, compact | `moor GET /v1/reservations \| jq -c '.reservations[]\|{id,name,mac,fixed_addresses,subnet_label}'` |
| Who has IP x | `moor GET /v1/reservations \| jq '.reservations[]\|select(.fixed_addresses\|index("x"))'` |
| Subnets / pools | `moor GET /v1/subnets`, `moor GET /v1/pools` (`.pools[]\|{id,key,subnet_label,ranges}`) |
| Free addresses | `moor GET /v1/subnets/<subnet-id>/grid` |
| Leases | `moor GET /v1/leases?subnet=<subnet-id>`, `moor POST /v1/leases/sync` |
| New host | `moor POST /v1/reservations '{"name":"x","mac":"aa:…","fixed_addresses":["192.168.30.40"]}'` (top-level hosts, `parent` defaults to global) |
| Change IP / MAC / name | `moor PATCH /v1/reservations/<id> '{"fixed_addresses":["…"]}'` (send only the fields that change, never `mac` and `hardware` together) |
| Set one option | `moor PUT /v1/reservations/<id>/options/host-name '{"value":"\"x\""}'` (the value is dhcpd text: strings keep their quotes, IPs and lists don't, e.g. `{"value":"192.168.10.10, 192.168.10.6"}`) |
| Delete option / host | `moor DELETE /v1/reservations/<id>/options/<name>`, `moor DELETE /v1/reservations/<id>` |
| Same on other scopes | `/v1/global`, `/v1/subnets/<id>`, `/v1/pools/<id>`, `/v1/shared-networks/<id>`, `/v1/groups/<id>`, `/v1/classes/<id>` + `/options/<name>`, `/statements` |
| Pool ranges | `moor PATCH /v1/pools/<id> '{"ranges":[{"low":"…","high":"…"}]}'` (the whole list; the key and the `location` change) |
| Several changes at once | `moor POST '/v1/draft/batch?dry_run=true' @ops.json`, then the same without `dry_run` |
| Undo the whole draft | `moor DELETE /v1/draft` (only a draft you made) |
| History | `moor GET /v1/revisions`, `moor GET /v1/deployments`, `moor GET /v1/operations` (batches, DNS records, change sets) |
| Drift, dhcpd state | `moor GET /v1/drift`, `moor GET /v1/live` |

Batch body (paths are full API paths, up to 1000 operations):

```json
{"operations": [
  {"method": "PATCH", "path": "/v1/reservations/host=…", "body": {"fixed_addresses": ["192.168.30.41"]}},
  {"method": "PUT",   "path": "/v1/reservations/host=…/options/host-name", "body": {"value": "\"printer\""}}
]}
```

A batch that creates an entity and then refers to it gets the id first from
`moor POST /v1/ids '{"kind":"host"}'` (see `moor spec /v1/ids`).

## Common mistakes

- `412` means the head moved after `moor` read the ETag (someone else wrote
  in between). Read the change again and redo it. Don't force it.
- `409 deployment_running` means a deployment or restore is in progress.
  Wait. Don't loop on it.
- Two hosts can't swap addresses in two separate writes, because the first
  one is a duplicate. Put both in one batch.
- `changed:false` in the answer means the write equalled the head. Nothing
  was stored, and that's not an error.
- Use `?view=deployed` on a list to read what is running now, not the draft.
