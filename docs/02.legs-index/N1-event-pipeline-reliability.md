# N1: Event pipeline reliability

- **State:** Next (not approved; Dan chooses)
- **Backlog:** [B-139](../01.legs-backlog/B-139-helper-spool-reset-past-the-api.md), [B-137](../01.legs-backlog/B-137-corrupt-cursor-or-spool-crash-loops.md), [B-135](../01.legs-backlog/B-135-helper-health-beyond-sockets.md), ~~[B-140](../01.legs-backlog/B-140-flaky-dhcpevent-timing-tests.md)~~/~~[B-154](../01.legs-backlog/B-154-flaky-testservertightappendloop.md)~~ (done, PR #105), [B-141](../01.legs-backlog/B-141-recreated-container-two-overlapping-gaps.md)

B-139 can skip events with no gap reported (breaks the silent-failure rule): add a spool epoch to the events protocol and cursor. Self-healing spool/cursor, helper health beyond sockets, fix the load-dependent flaky tests (gates currently run one at a time). Medium: plan and build in a day, deploy the next.
