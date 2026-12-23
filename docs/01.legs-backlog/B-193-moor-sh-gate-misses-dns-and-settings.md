# B-193: `moor.sh` does not gate DNS and settings writes

- **Status:** done in leg-25 (PR #220)
- **Area:** Process
- **Timeline group:** N9
- **Source:** housekeeping, 2026-12-23 (PR #184)

`gated()` in the `mooring-api` skill's `moor.sh` asks for `--go` on deploy, restore, reconcile, adopt, import, `PUT /v1/leases` and the dhcpd restart, but not on `POST /v1/dns/sweep`, `POST /v1/dns/findings/{id}/remove`, `PATCH /v1/settings/mooring` or `PATCH /v1/settings/lifecycle`. These take effect at once: the settings can switch DNS writes or automatic deletion on. `SKILL.md` describes every ungated write as a draft write and does not list the dhcpd restart.
