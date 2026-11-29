# Mooring API: container install guide

Every step that touches ns10 needs Dan's explicit go. Nothing here is run by
the build or the tests. Values such as `/dockerdata/mooring` and port `18443`
are ns10 examples; they live only in `.env` and in this guide. Unless stated,
commands on ns10 run from `/dockerdata/mooring`.
Run the ns10 steps as root (or with sudo).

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

1. Create the data folder (this also creates `/dockerdata/mooring`):
   `install -d -o 1000 -g 1000 -m 700 /dockerdata/mooring/data`.
   If Docker creates it instead, it is root-owned and `serve` refuses to start.
2. Copy `deploy/compose.yml` to `/dockerdata/mooring/compose.yml`.
3. Write `/dockerdata/mooring/.env` from `deploy/.env.example`: version tag,
   `MOORING_CONFIG_DIR=/dockerdata/data/isc-dhcp/config`,
   `MOORING_DATA_DIR=/dockerdata/mooring/data`, `MOORING_BIND` (ns10's LAN
   address), `MOORING_PORT=18443`, `MOORING_TLS_HOSTS` (the same address plus
   any name clients use). Compose refuses to start if any is unset. `.env`
   holds host addresses; never commit it.
4. `docker compose up -d`, then `docker compose ps` until the service is
   `healthy`.
5. Read the certificate fingerprint (SHA-256 of the certificate DER, hex):

       docker compose logs mooring-api | grep '"msg":"listening"'

   The `fingerprint` field is the value. Verify it from the laptop:

       openssl s_client -connect <addr>:18443 </dev/null 2>/dev/null \
         | openssl x509 -outform DER | sha256sum

   The two must match.

## 5. Token (needs Dan's go)

    docker compose exec mooring-api /mooring-api token create

The token is printed once on stdout; store it outside git. (With the service
stopped, `docker compose run --rm mooring-api token create` does the same.)

## 6. Calling the API

Base URL `https://<MOORING_BIND>:<MOORING_PORT>`, header
`Authorization: Bearer <token>`. The certificate is self-signed: after the
fingerprint was checked once (step 4.5), `curl -k` is acceptable; otherwise
save the certificate from `openssl s_client ... -showcerts` and pass it with
`--cacert`.

## 7. First import (needs Dan's go)

    curl -k -X POST -H "Authorization: Bearer $TOKEN" \
      https://<addr>:18443/v1/import/live

Imports the live file (`/config/dhcpd.conf`). The live file is read under the
request body limit (`MaxBody`, default 4 MiB = 4194304 bytes); a larger file
is refused, so compare it with your file's size first. If the config folder
is missing or unreadable the live endpoints answer 404 `no_live_file` or 503
`live_unreadable`.

## 8. Supervised workflow (each install on ns10 needs Dan's go)

1. Edit the draft through the API.
2. `GET /v1/draft/diff` and review.
3. Render, from `/dockerdata/mooring`:

       docker compose exec mooring-api /mooring-api render

   It prints two lines on stdout: the staged path, then its SHA-256 (never
   content). Record the SHA-256. Inside the container the path is
   `/data/staged/dhcpd.conf`; on the host it is
   `/dockerdata/mooring/data/staged/dhcpd.conf`.
4. Check the staged file with `dhcpd -t` in a throwaway container from the
   isc-dhcpd image: no network, never touching the running isc-dhcpd or the
   live file. Exit status 0 is required.

       IMG="$(docker inspect -f '{{.Image}}' isc-dhcpd)"   # the running container's exact image; confirm the name with docker ps
       docker run --rm --network none --read-only --user 1000:1000 \
         -v /dockerdata/data/isc-dhcp/config:/config:ro \
         -v /dockerdata/mooring/data/staged/dhcpd.conf:/config/dhcpd.conf:ro \
         --entrypoint dhcpd "$IMG" -t -4 -cf /config/dhcpd.conf; echo "exit $?"

5. Copy it over the live file, keeping a backup (backups hold the TSIG
   secret too):

       cd /dockerdata/data/isc-dhcp/config
       cp -p dhcpd.conf "dhcpd.conf.bak-$(date +%Y%m%dT%H%M%S)"
       install -o 1000 -g 1000 -m "$(stat -c %a dhcpd.conf)" /dockerdata/mooring/data/staged/dhcpd.conf dhcpd.conf.new
       sha256sum dhcpd.conf.new     # its hex must equal render's second line without the "sha256:" prefix
       mv dhcpd.conf.new dhcpd.conf # atomic rename in the same folder

   Both containers mount the folder, so they see the renamed file. If
   isc-dhcpd mounts the file itself (`docker inspect -f '{{json .Mounts}}'
   isc-dhcpd`), use `cat dhcpd.conf.new > dhcpd.conf` instead of `mv`.
6. Restart and check:

       docker restart isc-dhcpd
       docker ps --filter name=isc-dhcpd     # Up, not restarting
       docker logs --tail 50 isc-dhcpd

   If it is not running, roll back and do not adopt:
   `cp -p dhcpd.conf.bak-<stamp> dhcpd.conf && docker restart isc-dhcpd`.
7. Adopt. Get the draft head's ETag from the `ETag` response header of
   `GET /v1/draft`, check the live file, then adopt:

       curl -k -sI -H "Authorization: Bearer $TOKEN" https://<addr>:18443/v1/draft | grep -i '^etag'
       curl -k -s  -H "Authorization: Bearer $TOKEN" https://<addr>:18443/v1/live   # rendered_equal must be true
       curl -k -X POST -H "Authorization: Bearer $TOKEN" -H 'If-Match: <etag>' https://<addr>:18443/v1/live/adopt

   A 409 `live_drift` or `live_reformatted` means the live file is not what
   was rendered; investigate before retrying. (`-I` sends HEAD; if the
   server does not answer it, use `curl -k -s -D - -o /dev/null` instead.)

The staged file holds the TSIG secret (mode 0600 in the 0700 data folder).
Delete it after the copy (`rm /dockerdata/mooring/data/staged/dhcpd.conf`)
unless you want it for comparison.

## 9. Upgrade (needs Dan's go)

Build, deliver and check the ID as above, then:

    docker compose stop && cp -a data "data.bak-<old version>"
    # set the new MOORING_VERSION in .env
    docker compose up -d
    docker compose ps                    # healthy

Rollback:

    docker compose stop && rm -rf data && cp -a "data.bak-<old version>" data
    # set the old MOORING_VERSION in .env
    docker compose up -d

Keep the old image until the upgrade is accepted.

## 10. Uninstall (needs Dan's go)

`docker compose down`. The data folder (`/dockerdata/mooring/data`) is kept;
remove it by hand only if the data is no longer wanted. Remove the image with
`docker image rm mooring-api:<version>` if it is no longer wanted.
