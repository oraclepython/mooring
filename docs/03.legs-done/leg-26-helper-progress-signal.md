# Leg 26: helper progress signal (N13)

- **Delivered:** the helper notices a hung log or event stream (the streams check each other; after 30 quiet minutes they are reopened), repairs it from the saved position and reports it as `stream-hung` with a daily notification; a stream that stays stuck or a blocked follower makes the helper unhealthy and closes the gate
- **State:** merged and deployed on ns10: ✅ done 2026-12-24 (PR #228, ns10 c06e5d7; new `compose.yml` with two optional variables, no migration); notes [`leg-26-helper-progress-signal.md`](../design/leg-26-helper-progress-signal.md) · plan [`leg-26-helper-progress-signal.md`](../plans/leg-26-helper-progress-signal.md)
- **Backlog:** ~~[B-181](../01.legs-backlog/B-181-wedged-follower-stream-detection.md)~~; new: [B-197](../01.legs-backlog/B-197-leg-26-review-minors.md)

Dan, 2026-12-24: "approved" (plan, merge and deployment).
