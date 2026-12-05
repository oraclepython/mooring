-- disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- create "new_tokens" table
CREATE TABLE `new_tokens` (`id` text NOT NULL, `hash` blob NOT NULL, `created_at` datetime NOT NULL, `scope` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- copy rows from old table "tokens" to new temporary table "new_tokens"
INSERT INTO `new_tokens` (`id`, `hash`, `created_at`) SELECT `id`, `hash`, `created_at` FROM `tokens`;
-- drop "tokens" table after copying rows
DROP TABLE `tokens`;
-- rename temporary table "new_tokens" to "tokens"
ALTER TABLE `new_tokens` RENAME TO `tokens`;
-- create index "tokens_hash_key" to table: "tokens"
CREATE UNIQUE INDEX `tokens_hash_key` ON `tokens` (`hash`);
-- create "leases" table
CREATE TABLE `leases` (`id` text NOT NULL, `address` text NOT NULL, `client_key` text NOT NULL, `subnet_id` text NOT NULL DEFAULT (''), `statements` blob NOT NULL, `starts` datetime NULL, `ends` datetime NULL, `cltt` datetime NULL, `first_seen` datetime NOT NULL, `last_seen` datetime NOT NULL, PRIMARY KEY (`id`));
-- create index "lease_address" to table: "leases"
CREATE INDEX `lease_address` ON `leases` (`address`);
-- create index "lease_subnet_id" to table: "leases"
CREATE INDEX `lease_subnet_id` ON `leases` (`subnet_id`);
-- create "lease_history" table
CREATE TABLE `lease_history` (`id` text NOT NULL, `address` text NOT NULL, `client_key` text NOT NULL, `subnet_id` text NOT NULL DEFAULT (''), `statements` blob NOT NULL, `starts` datetime NULL, `ends` datetime NULL, `cltt` datetime NULL, `first_seen` datetime NOT NULL, `last_seen` datetime NOT NULL, `ended_at` datetime NOT NULL, `end_state` text NOT NULL, PRIMARY KEY (`id`));
-- create index "leasehistory_ended_at" to table: "lease_history"
CREATE INDEX `leasehistory_ended_at` ON `lease_history` (`ended_at`);
-- create index "leasehistory_subnet_id" to table: "lease_history"
CREATE INDEX `leasehistory_subnet_id` ON `lease_history` (`subnet_id`);
-- create index "leasehistory_address" to table: "lease_history"
CREATE INDEX `leasehistory_address` ON `lease_history` (`address`);
-- create "lease_sync" table
CREATE TABLE `lease_sync` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `at` datetime NOT NULL, `read_at` datetime NOT NULL, `inode` integer NOT NULL, `size` integer NOT NULL, `mtime` datetime NOT NULL, `dhcpd_started_at` datetime NULL, `authoring_byte_order` text NOT NULL DEFAULT (''), `counts` blob NOT NULL, `findings` blob NOT NULL);
-- create index "leasesync_read_at" to table: "lease_sync"
CREATE INDEX `leasesync_read_at` ON `lease_sync` (`read_at`);
-- enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
