# Deployments: pages, retention and preserved copies

Status: **approved by Dan 2026-12-24**. Leg 27: [notes](leg-27-deployment-retention.md), [plan](../plans/leg-27-deployment-retention.md).

## 1. Why

The Deployments page loads every deployment (142 on ns10, the oldest from
2026-11-30) and Mooring never removes one. Dan wants the list paged, old
deployments removed by rule, and a copy he sets aside himself that no rule
can touch, to go back to in an emergency.

**Not goals:** removing stored revisions or change history; copying
anything off ns10; deleting stale reservations (that stays off).
**It has failed if** a clean-up touches the live `dhcpd.conf`, a preserved
copy, or a file Mooring did not make.

## 2. Pages

- Deployments page: the shared pager, newest first, default page size from
  Settings › Mooring, page and size in the URL. The API already takes
  `limit` and `offset`; the store query becomes paged too.
- The overview asks for its five newest only.

## 3. Retention (Dan's numbers)

| Rule | Value | Minimum kept |
| --- | --- | --- |
| Normal | older than **30 days** is removed | the current deployment and the **10** before it stay |
| Hard limit | older than **6 months** is removed | **none** |

- The three numbers are settings in Settings › Mooring, with these values as
  defaults. Saving shows first how many deployments are due under them.
- Claude's call: the 10 counts deployments that were applied, because only
  those can be restored. Failed ones go at 30 days.
- The hard limit has no exception for the current deployment. Its record and
  backups go, while the live file and dhcpd are untouched. Only a deployment
  still running is skipped.
- Removing a deployment removes its record and both backup files (beside
  `dhcpd.conf`, and in Mooring's data folder). Files go first, by the exact
  name in the record. A missing file is fine. If a file cannot be deleted,
  the record stays, the failure is logged and raised as a notification, and
  the next clean-up tries again.
- Stored revisions and change history stay, each under its present rules.
  Revisions contain the TSIG secret, so it remains in the database.
- **What runs it:** the `mooring-api` container itself, in the housekeeping
  loop that already prunes the audit log. No cron job, no new service.
  - On a schedule: when the API starts, then every `audit_prune_hours`
    (24 by default). Age passes without any event, so a timer is needed.
  - On demand: right after a deployment or restore ends. Saving the retention
    settings removes nothing (Dan, 2026-12-25, #277; it did until then).
  - By hand (Dan, 2026-12-24): a **Clean up now** button on the Deployments
    page. It runs the same clean-up with the saved rules and takes no limits
    of its own, so it can never remove more than the schedule would. It first
    says how many deployments would go and asks; with none, it says so.
    Afterwards it shows how many were removed and any that failed.
  - Never during a deployment, restore or restart: it is skipped, and the end
    of that operation starts it. A deployment cannot start in the middle of a
    clean-up. Each removal is logged.
- A history entry whose deployment is gone says "removed by retention"
  instead of linking to an error.

## 4. Preserved copies

**Preserve current deployment** (on the Deployments page, with a short note
such as "before the VLAN change") makes a complete copy of what is live now.

- **Contents:** the deployment record, `dhcpd.conf` as it is live (TSIG keys
  included), `dhcpd.leases` as it is at that moment, the configuration data
  (the revision's model), a snapshot of Mooring's database, and a manifest
  with a SHA-256 for each file.
- **Place:** a folder of its own in Mooring's data folder
  (`preserved/<id>/`, folder 0700, files 0600), written completely or not
  at all. It has its own id and record.
- **Exempt:** neither retention rule reads preserved copies, and they do not
  count towards the 10. Only Dan removes one, by hand, with a confirmation.
  Several may exist (Claude's call).
- **Refused** while a deployment runs, or when the live file has drifted:
  the copy would not match Mooring's data.
- **Shown** in a "Preserved" section above the list: note, time, original
  deployment, whether the checksums still match, Restore, Delete. Secrets
  are never shown, and there is no download.
- **Restore** goes through the normal restore: draft must be empty, drift
  check, `dhcpd -t`, backup, install, restart. It works after the original
  deployment is gone.
- **Leases are not put back by Restore** (Claude's call). An old leases file
  makes dhcpd forget current leases, so it can hand out addresses in use.
  `deploy/README.md` gets the by-hand steps for the leases file, and for a
  full recovery from the folder when Mooring's database is lost.
- **Restore reminder** (Dan): the table below is shown in the Restore dialog,
  in `deploy/README.md`, and as `RESTORE.txt` inside every copy.

  | Item | Restore button | By hand |
  | --- | --- | --- |
  | `dhcpd.conf`, with its TSIG keys | yes | |
  | Mooring's configuration data (becomes the current state) | yes | |
  | Backup of the file being replaced | yes | |
  | dhcpd test and restart | yes | |
  | `dhcpd.leases` | | only if the current file is lost or damaged; stop dhcpd first |
  | Mooring's database (history, settings, tokens) | | only if the database is lost; stop Mooring first |
  | `.env`, `.env.leases`, TLS key | | not in the copy; from your own backup |

- **Left out:** `.env`, `.env.leases` and the TLS key, which belong to the
  installation, not to a deployment.
- The copy sits on ns10's disk, so it does not survive losing that disk.

## 5. Approaches

1. **A separate, self-contained copy (recommended).** Retention needs no
   exception, and the copy works even if the original record or the database
   is lost. Costs disk space and a new table.
2. **A "preserved" mark on the ordinary record.** Less to build, but every
   clean-up must honour the mark, and the deployment's own backup holds the
   file from *before* it, not the one it installed.

## 6. Order of work

One leg, three slices, each deployed alone: pages; preserved copies;
retention. Preserving comes before anything is deleted. The first normal
removals fall due on 2026-12-30 (30 days after the oldest).

## 7. Tests that decide it

Both rules at their edges (10 and 11 kept, 30 days, 6 months with no
minimum); an undeletable file keeps its record; other files in the config
folder are untouched; a preserved copy survives both rules and restores
after its original is gone; a failed copy leaves nothing behind; no secret
in any answer or log.
