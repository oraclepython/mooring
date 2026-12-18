-- disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- create "new_mooring_settings" table
CREATE TABLE `new_mooring_settings` (`id` text NOT NULL, `impact_notes` bool NOT NULL DEFAULT (true), `page_size` integer NOT NULL DEFAULT (25), `time_display` text NOT NULL DEFAULT ('local'), `session_idle_minutes` integer NOT NULL DEFAULT (30), `session_max_hours` integer NOT NULL DEFAULT (12), `drift_safety_poll` bool NOT NULL DEFAULT (true), `drift_safety_poll_seconds` integer NOT NULL DEFAULT (60), `restart_wait_seconds` integer NOT NULL DEFAULT (30), `leases_stale_minutes` integer NOT NULL DEFAULT (12), `dns_writes` bool NOT NULL DEFAULT (false), `dns_sweep_hours` integer NOT NULL DEFAULT (24), `history_days` integer NOT NULL DEFAULT (180), `lease_history_days` integer NOT NULL DEFAULT (90), `audit_retention_days` integer NOT NULL DEFAULT (365), `audit_prune_hours` integer NOT NULL DEFAULT (24), `leases_debounce_ms` integer NOT NULL DEFAULT (2000), `leases_safety_net_seconds` integer NOT NULL DEFAULT (300), `version` integer NOT NULL DEFAULT (0), `updated_at` datetime NOT NULL, PRIMARY KEY (`id`));
-- copy rows from old table "mooring_settings" to new temporary table "new_mooring_settings"
INSERT INTO `new_mooring_settings` (`id`, `impact_notes`, `page_size`, `time_display`, `session_idle_minutes`, `session_max_hours`, `drift_safety_poll`, `drift_safety_poll_seconds`, `restart_wait_seconds`, `leases_stale_minutes`, `dns_writes`, `dns_sweep_hours`, `history_days`, `lease_history_days`, `audit_retention_days`, `audit_prune_hours`, `version`, `updated_at`) SELECT `id`, `impact_notes`, `page_size`, `time_display`, `session_idle_minutes`, `session_max_hours`, `drift_safety_poll`, `drift_safety_poll_seconds`, `restart_wait_seconds`, `leases_stale_minutes`, `dns_writes`, `dns_sweep_hours`, `history_days`, `lease_history_days`, `audit_retention_days`, `audit_prune_hours`, `version`, `updated_at` FROM `mooring_settings`;
-- drop "mooring_settings" table after copying rows
DROP TABLE `mooring_settings`;
-- rename temporary table "new_mooring_settings" to "mooring_settings"
ALTER TABLE `new_mooring_settings` RENAME TO `mooring_settings`;
-- enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
