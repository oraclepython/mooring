-- create "host_lifecycle" table
CREATE TABLE `host_lifecycle` (`id` text NOT NULL, `tracked_since` datetime NOT NULL, `last_seen` datetime NULL, `last_mac` text NOT NULL DEFAULT (''), `stale_marked` datetime NULL, PRIMARY KEY (`id`));
-- create "lifecycle_settings" table
CREATE TABLE `lifecycle_settings` (`id` text NOT NULL, `tracking_new_reservations` bool NOT NULL DEFAULT (true), `stale_enabled` bool NOT NULL DEFAULT (true), `stale_after_days` integer NOT NULL DEFAULT (14), `delete_enabled` bool NOT NULL DEFAULT (false), `delete_after_days` integer NOT NULL DEFAULT (90), `dynamic_cleanup_enabled` bool NOT NULL DEFAULT (true), `dynamic_grace_minutes` integer NOT NULL DEFAULT (60), `seeded` bool NOT NULL DEFAULT (false), `version` integer NOT NULL DEFAULT (0), `updated_at` datetime NOT NULL, PRIMARY KEY (`id`));
-- create "notifications" table
CREATE TABLE `notifications` (`id` text NOT NULL, `type` text NOT NULL, `severity` text NOT NULL DEFAULT ('info'), `title` text NOT NULL, `entity` text NOT NULL DEFAULT (''), `detail` json NULL, `time` datetime NOT NULL, `read_at` datetime NULL, PRIMARY KEY (`id`));
-- create index "notification_time_id" to table: "notifications"
CREATE INDEX `notification_time_id` ON `notifications` (`time`, `id`);
-- create index "notification_type_time" to table: "notifications"
CREATE INDEX `notification_type_time` ON `notifications` (`type`, `time`);
-- create index "notification_read_at" to table: "notifications"
CREATE INDEX `notification_read_at` ON `notifications` (`read_at`);
-- create "outages" table
CREATE TABLE `outages` (`id` text NOT NULL, `start` datetime NOT NULL, `end` datetime NULL, `reason` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- create index "outage_start" to table: "outages"
CREATE INDEX `outage_start` ON `outages` (`start`);
-- create index "outage_end" to table: "outages"
CREATE INDEX `outage_end` ON `outages` (`end`);
-- create "watches" table
CREATE TABLE `watches` (`id` text NOT NULL, `type` text NOT NULL, `target_kind` text NOT NULL, `target` text NOT NULL, `notify` bool NOT NULL DEFAULT (true), `auto` bool NOT NULL DEFAULT (false), `created` datetime NOT NULL, PRIMARY KEY (`id`));
-- create index "watch_type_target_kind_target" to table: "watches"
CREATE UNIQUE INDEX `watch_type_target_kind_target` ON `watches` (`type`, `target_kind`, `target`);
-- create index "watch_target_kind_target" to table: "watches"
CREATE INDEX `watch_target_kind_target` ON `watches` (`target_kind`, `target`);
