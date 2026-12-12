# Mooring

Mooring manages ns10's ISC-DHCP configuration (`dhcpd.conf` in the
`isc-dhcpd` container) through a REST API instead of a laptop tool over SSH.

It replaces [`dhcpres`](https://github.com/oraclepython/dhcpres), the Python
CLI that keeps `dhcpd.conf` in SQLite and changes ns10 through plan → apply.
`dhcpres` stays the reference implementation until Mooring takes over.

"Mooring" is a working name. Alternatives still open: Lessor, Leash, Dibs,
Quartermaster.

## Parts

| Part | Runs on | Does |
| --- | --- | --- |
| `mooring-api` | ns10, own container next to `isc-dhcpd` | source of truth; per-region CRUD with value and grammar validation; drafts, deployments, rollback. Built |
| `mooring-helper` | ns10, its own container (no network; the only one with the Docker socket) | the API's only way to test config and restart dhcpd. Built |
| `moor` | laptop/desktop | single static client binary for the API. Not built yet |

All written in Go.

Status: legs 1-6b, 8a and 8b are merged into main. Legs 8c and 7a are built
and awaiting merge. Leg 7b is built on `leg/7b-api-blocks`, awaiting review.
ns10 runs the 8b build: the live config is imported and in sync, and
deployments go through the API.

Web UI: `https://<host>:<port>/`, log in with an API token ([`deploy/README.md`](deploy/README.md) §13).

Install, deploy, rollback and drift: [`deploy/README.md`](deploy/README.md).
Design and history are in `docs/`: the design
[`docs/design/2026-11-19-mooring-design.md`](docs/design/2026-11-19-mooring-design.md),
per-leg notes and plans (`docs/design/leg-NN-*.md`, `docs/plans/leg-NN-*.md`),
[`docs/backlog.md`](docs/backlog.md) (one file per entry in `docs/01.legs-backlog/`) and
[`docs/design/decisions-index.md`](docs/design/decisions-index.md).

## Development

The gate: `scripts/gate.sh` runs gofmt, vet, staticcheck, the tests and a
static build, plus the pinned-dhcpd run when `internal/conf` changed. It
prints `gate: green` when all pass.

Fuzzing:

    go test -fuzz=FuzzLex -fuzztime=30s ./internal/conf/lexer/
    go test -fuzz=FuzzParse -fuzztime=60s ./internal/conf/parser/
    go test -fuzz=FuzzParse -fuzztime=30s ./internal/conf/expr/

dhcpd tests (need Docker; skipped unless `MOORING_DHCPD=1`). They run the
pinned dhcpd 4.4.3-P1 image against the generated corpus. On a machine whose
Docker context is not the default, set `DOCKER_CONTEXT=default` per command:

    MOORING_DHCPD=1 DOCKER_CONTEXT=default go test -count=1 ./...

Rewrite the committed dhcpd verdicts after a catalogue change (review the
diff of `testdata/corpus/dhcpd-verdicts.golden`):

    MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/catalogue/ -run TestCorpusAgainstDhcpd -update

Anonymise a live config into a fixture:

    go run ./tools/anonymise -domain <site-domain> <in> <out>

`TestLiveRoundTrip` and `TestFixtureIsAnonymised` run only where the
gitignored `template/live/` exists; elsewhere they skip.
