# N6: API refactor (structure only)

- **State:** Next (not approved; Dan chooses)
- **Backlog:** [B-095](../01.legs-backlog/B-095-legacy-api-tests-run-through-a.md), [B-106](../01.legs-backlog/B-106-shared-socket-listen-helper.md), [B-115](../01.legs-backlog/B-115-batch-body-decoded-twice-legacy-name.md), [B-118](../01.legs-backlog/B-118-stage-skips-the-batch-s-base.md), [B-119](../01.legs-backlog/B-119-stage-stale-etag-with-an-invalid.md), [B-120](../01.legs-backlog/B-120-stage-applies-steps-0-step-only.md)

Move about 230 legacy tests off the name-to-id translation; split `internal/api/blocks.go` (about 1,900 lines); share one `listen()` helper; fix the Stage and batch order issues. No behaviour change apart from B-118–B-120. Medium.
