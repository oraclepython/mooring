-- create "preserved" table
CREATE TABLE `preserved` (`id` text NOT NULL, `note` text NOT NULL DEFAULT (''), `revision_id` text NOT NULL, `deployment_id` text NOT NULL DEFAULT (''), `rendered_sha256` text NOT NULL, `manifest_sha256` text NOT NULL, `created` datetime NOT NULL, `size` integer NOT NULL DEFAULT (0), PRIMARY KEY (`id`));
-- create index "preserved_created_id" to table: "preserved"
CREATE INDEX `preserved_created_id` ON `preserved` (`created`, `id`);
