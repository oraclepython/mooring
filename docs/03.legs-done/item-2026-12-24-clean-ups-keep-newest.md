# Automatic clean-ups keep the newest deployments

- **Delivered:** the clean-ups Mooring runs by itself keep the current deployment and the `deployment_keep` (default 10) before it past the hard limit too, so a wrong clock cannot remove them all; Clean up now still follows the hard limit without a minimum, and the page says so
- **State:** ✅ done 2026-12-24 (PR #245; ns10 2100ade; no migration, `compose.yml` unchanged)
- **Backlog:** ~~[B-200](../01.legs-backlog/B-200-clean-up-with-a-clock-far-ahead.md)~~
