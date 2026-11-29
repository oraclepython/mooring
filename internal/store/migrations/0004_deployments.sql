-- create "deployments" table
CREATE TABLE `deployments` (`id` text NOT NULL, `revision_id` text NOT NULL, `status` text NOT NULL, `rendered_sha256` text NOT NULL, `backup` text NOT NULL DEFAULT (''), `problems` json NULL, `started` datetime NOT NULL, `finished` datetime NULL, PRIMARY KEY (`id`));
-- create index "deployment_started" to table: "deployments"
CREATE INDEX `deployment_started` ON `deployments` (`started`);
