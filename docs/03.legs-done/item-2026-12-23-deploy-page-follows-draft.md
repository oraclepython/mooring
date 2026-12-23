# The Deploy page follows the draft

- **Delivered:** after a deployment, the same tab no longer hides a newly staged draft behind the old result. The Deploy page shows a named or running operation, a failure not seen yet, else the draft or "Nothing to deploy". Deploy now sends the ETag of the diff on screen, so a draft changed since is refused. New event `draft` on the event stream: the draft bar, Diff, Test and Deploy pages follow the draft in every tab, without polling. The batch page has "Review and deploy" after staging
- **State:** merged and deployed on ns10: ✅ done 2026-12-23 (issue #201, PR #202, ns10 8855e8b; no migration, compose or env change)
- **Backlog:** — (reported by Dan, 2026-12-23)
