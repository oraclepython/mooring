# Leg 17: UI redesign (N11)

- **Delivered:** the UI redesign in six slices (17a–17e): `/api/v1`, new shell, entity pages, Settings, operations and monitoring, export and clean-up
- **State:** merged and deployed on ns10, all slices done: 17a ✅ done 2026-12-12 (PR #74, deployed to ns10 at 99023d5, backup data.bak-09f9e43); 17b ✅ done 2026-12-12 (PR #78, deployed to ns10 at 4bbb93d, backup data.bak-99023d5); 17b2 ✅ done 2026-12-12 (PR #80, deployed to ns10 at 22c41d6, backup data.bak-4bbb93d); 17c1 ✅ done 2026-12-13 (PR #82, deployed to ns10 at bd3778d, backup data.bak-22c41d6); 17c2 ✅ done 2026-12-17 (PR #85, deployed to ns10 at 526ca63, backup data.bak-bd3778d; minors B-174); 17d ✅ done 2026-12-18 (PR #94, deployed to ns10 at 6bbd09a, backup data.bak-eef73d1); 17e ✅ done 2026-12-18 (PR #98, deployed to ns10 at 4f6769c, backup data.bak-6bbd09a; compose.yml replaced, old kept as compose.yml.6bbd09a)
- **Backlog:** [B-166](../01.legs-backlog/B-166-ui-redesign.md), ~~[B-167](../01.legs-backlog/B-167-17a-review-minors.md)~~, [B-168](../01.legs-backlog/B-168-blocks-editor.md), [B-169](../01.legs-backlog/B-169-17b-review-minors.md), [B-171](../01.legs-backlog/B-171-17b-pages-on-entitypage.md), [B-172](../01.legs-backlog/B-172-17b2-review-minors.md), [B-173](../01.legs-backlog/B-173-17c1-review-minors.md)

Design: [`design/2026-12-12-ui-redesign-design.md`](../design/2026-12-12-ui-redesign-design.md). Legs: 17a Foundation (`/api/v1`, allowed origins and trusted proxies, page object on the Network lists, new shell, shared components, Overview); 17b entity pages (catalogue, structured statements; reservation, subnet, pool, Global); 17b2 DHCP config entity pages (split from 17b, Dan 2026-12-12); 17c1 Settings › DHCP server (impact notes, provenance) and 17c2 Mooring options (split, Dan 2026-12-12); 17d operations and monitoring (deploy 202 + steps, live log, FQDN); 17e export and clean-up.

Leg 17a notes: [`design/leg-17a-ui-foundation.md`](../design/leg-17a-ui-foundation.md).

Leg 17b notes: [`design/leg-17b-entity-pages.md`](../design/leg-17b-entity-pages.md) (merged, PR #78).

Leg 17b2 notes: [`design/leg-17b2-config-entity-pages.md`](../design/leg-17b2-config-entity-pages.md) (merged, PR #80).

Leg 17c1 notes: [`design/leg-17c1-settings-dhcp.md`](../design/leg-17c1-settings-dhcp.md) (merged, PR #82).

Leg 17c2 notes and plan: [`design/leg-17c2-mooring-options.md`](../design/leg-17c2-mooring-options.md), [`plans/leg-17c2-mooring-options.md`](../plans/leg-17c2-mooring-options.md).

Leg 17d notes and plan: [`design/leg-17d-operations-monitoring.md`](../design/leg-17d-operations-monitoring.md), [`plans/leg-17d-operations-monitoring.md`](../plans/leg-17d-operations-monitoring.md).
Leg 17e notes and plan: [`design/leg-17e-export-cleanup.md`](../design/leg-17e-export-cleanup.md), [`plans/leg-17e-export-cleanup.md`](../plans/leg-17e-export-cleanup.md).
