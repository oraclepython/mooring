# N1: Event pipeline reliability

- **State:** ✅ done 2026-12-18 (20a: PRs #105, #106, #107; 20b: PR #110; deployed to ns10 at 500da1c) — leg 20, notes `docs/design/leg-20-event-pipeline-reliability.md`
- **Backlog:** ~~[B-139](../01.legs-backlog/B-139-helper-spool-reset-past-the-api.md)~~, ~~[B-137](../01.legs-backlog/B-137-corrupt-cursor-or-spool-crash-loops.md)~~, ~~[B-135](../01.legs-backlog/B-135-helper-health-beyond-sockets.md)~~, ~~[B-140](../01.legs-backlog/B-140-flaky-dhcpevent-timing-tests.md)~~/~~[B-154](../01.legs-backlog/B-154-flaky-testservertightappendloop.md)~~ (done, PR #105); ~~B-170~~, ~~B-179~~ done; B-135 partly → B-181, ~~[B-141](../01.legs-backlog/B-141-recreated-container-two-overlapping-gaps.md)~~

B-139 can skip events with no gap reported (breaks the silent-failure rule): add a spool epoch to the events protocol and cursor. Self-healing spool/cursor, helper health beyond sockets, fix the load-dependent flaky tests (gates currently run one at a time). Medium: plan and build in a day, deploy the next.
