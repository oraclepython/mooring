-- disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- create "new_deployments" table
CREATE TABLE `new_deployments` (`id` text NOT NULL, `revision_id` text NOT NULL, `status` text NOT NULL, `rendered_sha256` text NOT NULL, `backup` text NOT NULL DEFAULT (''), `record_only` bool NOT NULL DEFAULT (false), `problems` json NULL, `started` datetime NOT NULL, `finished` datetime NULL, PRIMARY KEY (`id`));
-- copy rows from old table "deployments" to new temporary table "new_deployments"
INSERT INTO `new_deployments` (`id`, `revision_id`, `status`, `rendered_sha256`, `backup`, `problems`, `started`, `finished`) SELECT `id`, `revision_id`, `status`, `rendered_sha256`, `backup`, `problems`, `started`, `finished` FROM `deployments`;
-- drop "deployments" table after copying rows
DROP TABLE `deployments`;
-- rename temporary table "new_deployments" to "deployments"
ALTER TABLE `new_deployments` RENAME TO `deployments`;
-- create index "deployment_started" to table: "deployments"
CREATE INDEX `deployment_started` ON `deployments` (`started`);
-- enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
