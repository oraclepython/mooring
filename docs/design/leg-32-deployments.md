# Leg 32: deployments and restores on DBOS — notes

Status: [plan](../plans/leg-32-deployments.md) written 2026-12-25, approved by Dan, 2026-12-25 ("approved, build it, open pr, merge and deploy"), in progress. Asked for by Dan the same day: "migrate deployment and restores to DBOS". Item: N17 (B-203). Design: [`2026-12-24-durable-operations-design.md`](2026-12-24-durable-operations-design.md) §5, slice D.

**Goal:** a deployment or restore that a stop of Mooring interrupts is brought to a true end: Mooring finishes the record by itself when dhcpd already runs the new file, and otherwise says what is live and offers what can be done. Today it is only marked `interrupted` (gaps G4, G5, G9).
**Not in this leg:** the separate steps for the automatic deletion (design §4.2). It stays off, and its deployments get the new behaviour because they use the same code. Also not: the dhcpd restart button.

## 1. Findings (main 65e7317, from the code)

- `draft.BeginDeploy` and `beginRestore` make the row under the pipeline's lock, `deploy.Install` does the work outside it, and the record step moves the base and sets the row `applied` in one transaction (since leg 29a).
- At a start `recoverInterrupted` marks every `running` row `interrupted`, before DBOS starts. Nothing looks at the live file.
- **The design's table has a gap.** "Old file live → failed, nothing was installed" is wrong when Mooring stops while it puts the old file *back*: the old file is live, but dhcpd may be stopped or still on the new one. The live file's hash alone cannot tell; it needs a mark stored before the rename.
- The helper restarts dhcpd in its own container, so a restart can finish while the API is down. A probe right after the start can come too early.
- Whether dhcpd loaded the live file is known already: `dhcpdLoad` compares dhcpd's own start event and the file's hash.
- A change set reads its deployment's row; an `interrupted` row makes it ask a question of its own. With this leg one stop would ask Dan twice.
- `operations.result` can hold all the state needed: no migration.

## 2. Rulings (Claude's calls, approved with the plan; 19 to 23 refined at the start of the build)

1. One DBOS workflow `deployment` for deployments and restores: **save** (row and operation, one transaction), **run** (outside), **close** (database). Its input is an id only; no configuration and no secret goes to DBOS.
2. **`deploy.Install` keeps its steps, order and checks.** Its progress is stored in the operation. DBOS does not run the installation's parts as steps of its own (this differs from design §5): a part that is repeated blindly after a crash could install or restart twice, so after a crash Mooring looks first.
3. Two marks are stored **before** the action they name: "about to replace the live file" and "about to put the old file back". If the first cannot be stored, the deployment is refused and nothing has changed. If the second cannot, the old file is put back all the same: DHCP comes first.
4. **Mooring never replaces the live file and never restarts dhcpd because it came back up.** After a start it only looks, and writes its own records.
5. What it finds decides. "Loaded" means dhcpd runs on the file that is live:

   | Live file | dhcpd | Result |
   | --- | --- | --- |
   | old, never replaced | any | `failed`: "nothing was installed"; the draft is kept |
   | old, put back | loaded | `restored`; the draft is kept |
   | new | loaded | the record is finished: `applied`, "finished after a restart of Mooring" |
   | old, put back, or new | not loaded, or stopped | asks Dan |
   | neither | any | asks Dan |
   | not readable, or the helper is silent | — | asks Dan, and looks again when the helper is back |

6. Before it asks because dhcpd has not loaded the file, it waits once for the restart wait time, for dhcpd's start event. No polling.
7. The answers, on the operation's page and through `POST /v1/operations/{id}/resolve`: **finish** (restart dhcpd on the live file and record what is live), **put the old file back** (from the backup, whose hash is checked, then restart) and **acknowledge** (Dan has dealt with it by hand; the row stays `interrupted` and drift shows the rest). Each looks again before it acts. Only those that fit are offered; with "neither" only put back and acknowledge.
8. While the question is open, the row says `interrupted` and every write to the draft, deployment, restore, reconcile and import is refused with 409 `deployment_unresolved` and a link to it. Reading goes on. The reason: the answer decides which revision is the base.
9. If dhcpd loads the live file meanwhile, by whatever means, the question closes by itself by the table above.
10. The record step stores base, row, change history and the operation's end in one transaction, for the first run and for a finish after a restart alike. DNS sweeps follow after it, as now.
11. The deploy console reads the stored steps, so it survives a restart (G9). The answers of `POST /v1/deployments` and of the restore do not change, neither waiting nor with `Prefer: respond-async`.
12. A change set waits for its deployment's operation and never asks about it itself. Questions of change sets that are open at the upgrade keep their `acknowledge`.
13. If DBOS cannot begin the operation, the deployment is refused before anything is touched. The way out is the manual install, `deploy/README.md` §9.
14. A planned stop first waits for the running deployment, then stops DBOS.
15. The clean-up never removes an open deployment, its revision or its backup.
16. Rows without an operation (from before this leg) are marked `interrupted` as today. No migration; the previous version can run on the new data.
17. Notification `deployment-attention` (error) when it asks. Web: the band and the Activity list of leg 31, no new menu.
18. `workflowVersion` stays "1": the existing workflows keep their steps.
19. The operation has the deployment's own id. The pipeline writes the end itself, in one transaction (ruling 10); DBOS's **close** only confirms it. So a fault of DBOS in the middle of a deployment holds nothing up, and DBOS's part is to take an interrupted one up again.
20. Whether dhcpd runs on the live file is asked of the helper: "did dhcpd's start marker come after the live file was written, and does it still run?" The file's modification time is used, not its change time: the target's entrypoint changes the owner at each start.
21. A deployment without the first mark never touched the live file: it is `failed` without looking further, whatever the file is now.
22. The answers need no workflow of their own. A stop during one leaves the question open, and the next look decides by the same table.
23. The restart button stays usable while the question is open: it is one way to answer it. A deployment whose put-back failed while Mooring was running ends as `restore_failed`, as today, and blocks nothing.
24. (During the build, 2026-12-25.) An open deployment that newer work has overtaken, seen by the draft's base having moved, closes by itself as `cancelled`, without a look, a question or a notification; so does one whose row is gone or whose state cannot be read. It happens after a rollback to an older version that then deployed or adopted. Putting its old file back would undo the newer deployment.
25. (During the build, 2026-12-25.) While a question is open the dhcpd gate is closed (`deploying`): DNS jobs go by the base, which may not be what dhcpd serves. The lifecycle clock stops with it, so nothing becomes stale because of an open question.

26. From the whole-branch review, 2026-12-25, Claude: `put_back` looks first,
    as `finish` does. If dhcpd meanwhile runs on the new file, the deployment
    ends as applied; if somebody changed the file since the question was
    asked, nothing is replaced and the question is asked anew with that
    reason. `finish` does not restart a dhcpd that runs on the file when only
    the record failed. The hooks (history, DNS, lifecycle) run once, when the
    end is recorded. A look that finds the pipeline busy is made when that
    ends. An answer or a restart by hand that comes during a look waits
    for it (a second or so) and is not refused.

## 3. Results (2026-12-25)

- Built: marks, look and put-back (f068b30), store and the workflow `deployment` (3dbefa7), the pipeline (f6f9d1f, 23ec96d, 0e1d24a), start, events and stop (66529fd, 6d923a4), API and answers (594dccd, e7b2a3b), web (755eea9), kill tests (478c303), fixes after the review (872b0a7, be83291, 655d0a4). PR #271, merged as d742006.
- The whole-branch review found no way for a start, an event or a look to replace the live file or restart dhcpd. It found history stored twice after a failed record, `put_back` acting without looking, looks lost while the pipeline is busy, and a needless restart on `finish`: all fixed (ruling 26). Two rare ones are left ([B-209](../01.legs-backlog/B-209-leg-32-review-minors.md)).
- The end-to-end tests then found that an answer right after the question was refused for about a second, because a second look was under way: fixed in 655d0a4.
- Checks on 655d0a4: the full gate (1019 API tests) and all 51 end-to-end tests. Five of them are new and kill or stop the API at each point against a real dhcpd. Not driven there: a put-back that was not restarted yet, then answered; unit tests cover it.
- Upgrade of a copy from b4afd30: passed; the old version also runs on the new data.
- ns10: about 6 s down, no row lost, dhcpd not restarted, no drift. No deployment was run on ns10 as a test.
