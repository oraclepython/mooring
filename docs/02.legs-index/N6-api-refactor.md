# N6: API refactor (structure only)

- **State:** Now: leg 23, started 2026-12-22 on Dan's go. 23a (the three Stage bugs: ~~B-118~~, ~~B-119~~, ~~B-120~~) ✅ done 2026-12-22 (PRs #155, #156, #157), on ns10 f26362f; 23b (structure: ~~B-106~~, ~~B-115~~, `blocks.go` split) ✅ done 2026-12-22 (PR #161), on ns10 4fe522a; 23c (tests, B-095) approved by Dan 2026-12-22, building. Notes [`leg-23-api-refactor.md`](../design/leg-23-api-refactor.md) · plan [`leg-23-api-refactor.md`](../plans/leg-23-api-refactor.md)
- **Backlog:** [B-095](../01.legs-backlog/B-095-legacy-api-tests-run-through-a.md), [B-106](../01.legs-backlog/B-106-shared-socket-listen-helper.md), [B-115](../01.legs-backlog/B-115-batch-body-decoded-twice-legacy-name.md), [B-118](../01.legs-backlog/B-118-stage-skips-the-batch-s-base.md), [B-119](../01.legs-backlog/B-119-stage-stale-etag-with-an-invalid.md), [B-120](../01.legs-backlog/B-120-stage-applies-steps-0-step-only.md)

Move 130 legacy tests (357 lines) off the name-to-id translation; split `internal/api/blocks.go` (about 1,900 lines); share one `listen()` helper; fix the Stage and batch order issues. No behaviour change apart from B-118–B-120. Medium.
