-- create "history_gaps" table
CREATE TABLE `history_gaps` (`id` text NOT NULL, `time` datetime NOT NULL, `kind` text NOT NULL, `deployment_id` text NOT NULL DEFAULT (''), `revision_id` text NOT NULL DEFAULT (''), `detail` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- create index "historygap_time_id" to table: "history_gaps"
CREATE INDEX `historygap_time_id` ON `history_gaps` (`time`, `id`);
