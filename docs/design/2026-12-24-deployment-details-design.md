# Deployment details: path, file, differences — design

Status: approved by Dan 2026-12-24, with the marking inside a line; [plan](../plans/leg-28-deployment-details.md). Item: N16 (B-201).

## Why

Opening a deployment shows ids and checksums, not what it was. Dan wants to see where he is and get back to the same page of the list, see the whole `dhcpd.conf` of the
deployment, and see what differs.

## The page

```
Draft  Batch  Deploy  Deployments ...
Deployments › 24 Dec 2026, 15:08:37 EST          ‹ older  newer ›
Deployment of 24 Dec 2026, 15:08:37 EST   applied          [Restore]
[ Details ]  [ Changes ]  [ File ]
```

- **Path.** "Deployments" leads to the list as it was: page, page size and filter. They travel in the address (`from`), so a reload keeps them. Without them (from the history or
  a preserved copy) it leads to the first page. Older and newer keep them too and stay on the same tab.
- **Restore** is on the title line, on every tab (Dan). It is disabled with the reason unless the deployment was applied: the API refuses the others.
- **Details:** today's fields.
- **File:** the whole file in a scrolling window with line numbers and a search (count, next, previous).
- **Changes:** two switches, both in the address.
  - *What this deployment changed* (default): the file from just before it against the file it installed.
  - *What restoring it would change*: the live file on the server now, hand edits included, against the file of the deployment. Green comes back, red goes.
  - *Only the changes* (default, 3 lines around each) or *Whole file*, changes highlighted; next and previous change.
  - Like a git diff: `-` red, `+` green, the line numbers of both files, one column; the changed part inside a line in a stronger shade.

## Approaches for the difference

| Compare with | For | Against | |
| --- | --- | --- | --- |
| The file before | Short: median 4 lines on ns10, at most 55 | Says nothing about today | default |
| The live file now | What a restore would do | Median 325 lines for older ones | second view |
| The next deployment's file | — | The same as "before" of the next one | left out; older/newer instead |

## Where the files come from

- **Before:** the deployment's own backup, the exact file it replaced. It lives as long as the deployment, so removing older ones changes nothing. No backup: a record-only deployment
  changed no file and the page says so; one that failed or stopped before the backup has nothing to compare, and the page says that.
- **Installed:** the stored configuration of its revision, rendered, when its checksum is the recorded one; else a file with that checksum: the backup of the next deployment; else the
  rendering, marked "Written again from the stored configuration; the layout can differ from the file installed then."
- **Now:** the live file, also when it does not parse.

## Secrets

Texts are masked on the server before they are compared or sent (`deploy.Mask` with the secrets of both files). When a secret differs, the answer says so and the page shows "A key's secret
differs; it is not shown." No route returns an unmasked file, and there is no download.

## Out of scope

Editing, comparing two arbitrary deployments, side-by-side columns, colouring of dhcpd syntax.
