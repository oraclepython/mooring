# Mooring

Mooring manages ns10's ISC-DHCP configuration (`dhcpd.conf` in the
`isc-dhcpd` container) through a REST API instead of a laptop tool over SSH.

It replaces [`dhcpres`](https://github.com/oraclepython/dhcpres), the Python
CLI that keeps `dhcpd.conf` in SQLite and changes ns10 through plan → apply.
`dhcpres` stays the reference implementation until Mooring takes over.

"Mooring" is a working name. Alternatives still open: Lessor, Leash, Dibs,
Quartermaster.

## Parts (planned)

| Part | Runs on | Does |
| --- | --- | --- |
| `mooring-api` | ns10, own container next to `isc-dhcpd` | source of truth; per-region CRUD with value and grammar validation; drafts, deployments, rollback |
| `mooring-helper` | ns10 host, systemd socket | the API's only way to test config and restart dhcpd |
| `moor` | laptop/desktop | single static client binary for the API |

All written in Go. Status: design in progress; nothing built yet.
