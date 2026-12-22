# Leg 23: API refactor (N6)

- **Delivered:** Stage refuses what the batch test refuses (three bugs), one socket helper, a batch body decoded once, `blocks.go` split into seven files, a permanent test that no write route takes a name, and API tests that send ids themselves
- **State:** merged and deployed on ns10: ✅ done 2026-12-22 (23a: PRs #155, #156, #157, ns10 f26362f; 23b: PR #161, ns10 4fe522a; 23c: PR #163, tests only, nothing to deploy; no migration, compose or env change); notes [`leg-23-api-refactor.md`](../design/leg-23-api-refactor.md) · plan [`leg-23-api-refactor.md`](../plans/leg-23-api-refactor.md)
- **Backlog:** ~~[B-095](../01.legs-backlog/B-095-legacy-api-tests-run-through-a.md)~~, ~~[B-106](../01.legs-backlog/B-106-shared-socket-listen-helper.md)~~, ~~[B-115](../01.legs-backlog/B-115-batch-body-decoded-twice-legacy-name.md)~~, ~~[B-118](../01.legs-backlog/B-118-stage-skips-the-batch-s-base.md)~~, ~~[B-119](../01.legs-backlog/B-119-stage-stale-etag-with-an-invalid.md)~~, ~~[B-120](../01.legs-backlog/B-120-stage-applies-steps-0-step-only.md)~~; new: [B-188](../01.legs-backlog/B-188-leg-23-test-minors.md)

Dan, 2026-12-22: "start N6, including fixing the bugs."; plan of 23b and 23c: "approved, merge, deploy."
