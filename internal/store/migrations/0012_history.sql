-- create "history_entries" table
CREATE TABLE `history_entries` (`id` text NOT NULL, `time` datetime NOT NULL, `deployment_id` text NOT NULL DEFAULT (''), `revision_id` text NOT NULL DEFAULT (''), `cause` text NOT NULL, `by` text NOT NULL, `actor` text NOT NULL DEFAULT (''), `via` text NOT NULL DEFAULT (''), `entity` text NOT NULL, `kind` text NOT NULL, `name` text NOT NULL DEFAULT (''), `ips` json NOT NULL, `mac` text NOT NULL DEFAULT (''), `action` text NOT NULL, `changes` json NOT NULL, `before` json NULL, `after` json NULL, `reason` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- create index "historyentry_time_id" to table: "history_entries"
CREATE INDEX `historyentry_time_id` ON `history_entries` (`time`, `id`);
-- create index "historyentry_entity" to table: "history_entries"
CREATE INDEX `historyentry_entity` ON `history_entries` (`entity`);
-- create index "historyentry_deployment_id" to table: "history_entries"
CREATE INDEX `historyentry_deployment_id` ON `history_entries` (`deployment_id`);
