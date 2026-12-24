# Leg 27: deployments pages, preserved copies, retention — notes

Status: design approved by Dan 2026-12-24; [plan](../plans/leg-27-deployment-retention.md) approved 2026-12-24.
Item: N15 (B-198). Design: [`2026-12-24-deployment-retention-design.md`](2026-12-24-deployment-retention-design.md).

## 1. Findings (main 4acbbcd and ns10, read-only, 2026-12-24)

| Finding | Consequence |
| --- | --- |
| ns10: 142 deployments, all applied, oldest 2026-11-30 | The normal rule removes its first one on 2026-12-30 |
| `GET /v1/deployments` takes `limit`, `offset`, `q`, but reads every row first; both web readers send no limit | Page in the store and in the web |
| A deployment's backup is the file from before it | A preserved copy takes the live file itself |
| A restore uses the stored revision, not the backup file; revisions are append-only | A preserved copy stays restorable after its deployment is gone |
| The current state may have no deployment of its own (restore, reconcile and import make their own revision) | A copy names the base revision; its deployment is optional |
| The dhcpd gate and the DDNS reads accept that no applied deployment exists | The hard limit may remove the newest one |
| The API mounts the config folder, where `dhcpd.leases` also lives | No new mount |

## 2. Rulings (Claude's calls, open to Dan's correction)

1. The current deployment is the newest applied one; with the 10 before it, the newest 11 applied stay under the normal rule.
2. Age counts from `started`. The hard limit is in calendar months.
3. The normal rule can be switched off with 0 days, the hard limit with 0 months. The kept number is 0 to 1000.
4. Only a backup name of Mooring's own form (`<live name>.mooring-<stamp>-<last 8 of the id>`) is ever deleted.
5. A preserved copy whose database snapshot or leases file cannot be read fails as a whole; an absent leases file is recorded as absent.
6. A clean-up pass takes the pipeline's hold only when something is due: a pass follows every deployment, and the hold refuses the edits of that moment.
7. While a deployment is recorded later than the server's clock, nothing is removed; the pass notifies once a day, the page and the settings dialog say why.
8. An interrupted deployment has no backup name in its record; its backups are found by the form of ruling 4 and go with the record.
9. The settings page saves under the ETag its preview was read with, so nobody confirms one set of rules and saves another.

## 3. Left open by the review of 27c

- The end of a hold right after a reconcile can record the drift as put back by an edit (the label only; preserved copies have it too).
- A clock that is years ahead at boot makes every deployment older than the hard limit, and all go; the live file and the preserved copies stay. Sparing the newest 11 on unattended runs would prevent it, against Dan's "no minimum": his decision.
