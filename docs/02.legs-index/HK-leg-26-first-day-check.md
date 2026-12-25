# HK leg 26: check the first day on ns10

- **State:** ✅ done 2026-12-25: no `stream-hung` event, helper healthy, subscriber connected since the last upgrade, reopenings only with the cause "log stream quiet"
- **Notes:** [leg 26](../design/leg-26-helper-progress-signal.md)

Read-only: no `stream-hung` event without a cause (`GET /v1/dhcp-events?type=stream-hung`), the helper healthy, the event subscriber connected
without a break since 2026-12-24T08:12:46Z unless something was restarted, and "reopening" lines in the helper's log only after quiet periods.
Then tick the open line in the [plan](../plans/leg-26-helper-progress-signal.md).
