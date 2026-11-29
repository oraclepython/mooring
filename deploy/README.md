# Mooring API: container install guide

Every step that touches ns10 needs Dan's explicit go. Nothing here is run by
the build or the tests. Values such as `/dockerdata/mooring` and port `18443`
are ns10 examples; they live only in `.env` and in this guide.

## 1. What runs and what it can touch

One container, `mooring-api` (compose project `mooring`), runs as
`1000:1000`, read-only root filesystem, all capabilities dropped,
`no-new-privileges`. It touches two mounts only:

- the config folder, read-only at `/config` (the live `dhcpd.conf`; the API
  never writes it in this leg);
- the data folder at `/data` (database, certificate, staged file).

It listens on 8443 inside; the host port and address come from `.env`.

## 2. Build (laptop)

    deploy/build.sh

The last two lines are the tag (`mooring-api:<version>`) and the image ID.
Record both. A dirty tree is refused.

## 3. Deliver (needs Dan's go)

    docker save mooring-api:<version> | ssh <host> docker load
    docker image inspect -f '{{.Id}}' mooring-api:<version>   # on the host

The ID on the host must equal the ID recorded at build time. There is no
registry.

## 4. Install (needs Dan's go)

On ns10:

1. Copy `deploy/compose.yml` to `/dockerdata/mooring/compose.yml`.
2. Create the data folder owned by the container user:
   `install -d -o 1000 -g 1000 -m 700 /dockerdata/mooring/data`.
   (If Docker creates it, it is root-owned and `serve` refuses to start.)
3. Write `/dockerdata/mooring/.env` from `deploy/.env.example`: version tag,
   `MOORING_CONFIG_DIR=/dockerdata/data/isc-dhcp/config`,
   `MOORING_DATA_DIR=/dockerdata/mooring/data`, `MOORING_BIND` (ns10's LAN
   address), `MOORING_PORT=18443`, `MOORING_TLS_HOSTS` (the same address plus
   any name clients use). Compose refuses to start if any is unset.
4. `cd /dockerdata/mooring && docker compose up -d`
5. Read the certificate fingerprint from `docker compose logs mooring-api`
   and pin it in clients.

## 5. Token

    docker compose run --rm mooring-api token create

The token is printed once; store it outside git.

## 6. First import

    POST /v1/import/live

Imports the live file (`/config/dhcpd.conf`). The live file is read under the
request body limit (`MaxBody`); a larger file is refused. If the config
folder is missing or unreadable the live endpoints answer 404 `no_live_file`
or 503 `live_unreadable`.

## 7. Supervised workflow (each install on ns10 needs Dan's go)

1. Edit the draft through the API.
2. `GET /v1/draft/diff` and review.
3. `docker compose exec mooring-api /mooring-api render` writes the staged
   file `<data>/staged/dhcpd.conf` and prints its path and SHA-256 (never
   content).
4. Check it with `dhcpd -t` using the existing `isc-dhcpd` container
   (`wastrachan/dhcpd`), pointed at the staged file.
5. Keep a backup copy of the live file, then copy the staged file over it by
   hand (files are owned 1000:1000).
6. Restart `isc-dhcpd`.
7. `GET /v1/live`, then `POST /v1/live/adopt` with `If-Match` set to the
   draft head. A `live_drift` or `live_reformatted` answer (409) means the
   live file is not what was rendered; investigate before retrying.

The staged file holds the TSIG secret. It is mode 0600 in the 0700 data
folder; delete it after the copy, or leave it there.

## 8. Upgrade (needs Dan's go)

Build, deliver and check the ID as above, set the new `MOORING_VERSION` in
`.env`, then `docker compose up -d`. The data folder is kept.

## 9. Uninstall (needs Dan's go)

`docker compose down`. The data folder (`/dockerdata/mooring/data`) is kept;
remove it by hand only if the data is no longer wanted.
