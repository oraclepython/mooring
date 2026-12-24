# N13: Helper progress signal

- **State:** chosen by Dan 2026-12-23; design approved 2026-12-23; plan written, awaiting Dan's approval
- **Notes:** [leg 26](../design/leg-26-helper-progress-signal.md), [plan](../plans/leg-26-helper-progress-signal.md)
- **Backlog:** [B-181](../01.legs-backlog/B-181-wedged-follower-stream-detection.md)

Notice a hung log or event stream, or a stuck follower, while Docker still
answers. The design has to fit two rules of Dan's: no silent failures, and
no polling unless there is no way around it.
