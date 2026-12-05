-- disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- create "new_lease_sync" table
CREATE TABLE `new_lease_sync` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `at` datetime NOT NULL, `read_at` datetime NOT NULL, `inode` integer NOT NULL, `size` integer NOT NULL, `mtime` datetime NOT NULL, `dhcpd_started_at` datetime NULL, `authoring_byte_order` text NOT NULL DEFAULT (''), `server_duid` text NOT NULL DEFAULT (''), `counts` blob NOT NULL, `findings` blob NOT NULL);
-- copy rows from old table "lease_sync" to new temporary table "new_lease_sync"
INSERT INTO `new_lease_sync` (`id`, `at`, `read_at`, `inode`, `size`, `mtime`, `dhcpd_started_at`, `authoring_byte_order`, `counts`, `findings`) SELECT `id`, `at`, `read_at`, `inode`, `size`, `mtime`, `dhcpd_started_at`, `authoring_byte_order`, `counts`, `findings` FROM `lease_sync`;
-- drop "lease_sync" table after copying rows
DROP TABLE `lease_sync`;
-- rename temporary table "new_lease_sync" to "lease_sync"
ALTER TABLE `new_lease_sync` RENAME TO `lease_sync`;
-- create index "leasesync_read_at" to table: "lease_sync"
CREATE INDEX `leasesync_read_at` ON `lease_sync` (`read_at`);
-- enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
