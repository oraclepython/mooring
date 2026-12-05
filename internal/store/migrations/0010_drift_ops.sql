-- add column "body" to table: "draft_changes"
ALTER TABLE `draft_changes` ADD COLUMN `body` text NULL;
-- add column "ops" to table: "draft_changes"
ALTER TABLE `draft_changes` ADD COLUMN `ops` json NULL;
-- create "drift_events" table
CREATE TABLE `drift_events` (`id` text NOT NULL, `detected_at` datetime NOT NULL, `kind` text NOT NULL, `live_sha256` text NOT NULL, `inode` integer NOT NULL, `base_revision` text NOT NULL, `diff` json NULL, `changed` json NULL, `parse_error` text NOT NULL DEFAULT (''), `resolved_at` datetime NULL, `resolved_by` text NULL, PRIMARY KEY (`id`));
-- create index "driftevent_detected_at" to table: "drift_events"
CREATE INDEX `driftevent_detected_at` ON `drift_events` (`detected_at`);
