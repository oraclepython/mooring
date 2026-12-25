-- create "operations" table
CREATE TABLE `operations` (`id` text NOT NULL, `kind` text NOT NULL, `status` text NOT NULL, `idem_key` text NULL, `body_sha256` text NOT NULL DEFAULT (''), `etag` text NOT NULL DEFAULT (''), `result` json NULL, `created_at` datetime NOT NULL, PRIMARY KEY (`id`));
-- create index "operations_idem_key_key" to table: "operations"
CREATE UNIQUE INDEX `operations_idem_key_key` ON `operations` (`idem_key`);
-- create index "operation_created_at" to table: "operations"
CREATE INDEX `operation_created_at` ON `operations` (`created_at`);
