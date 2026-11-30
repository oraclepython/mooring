-- disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- create "new_audit_log" table
CREATE TABLE `new_audit_log` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `time` datetime NOT NULL, `token_id` text NOT NULL DEFAULT (''), `method` text NOT NULL, `path` text NOT NULL, `status` integer NOT NULL, `live_sha256` text NOT NULL DEFAULT (''), `count` integer NOT NULL DEFAULT (1), `remotes` integer NOT NULL DEFAULT (0));
-- copy rows from old table "audit_log" to new temporary table "new_audit_log"
INSERT INTO `new_audit_log` (`id`, `time`, `token_id`, `method`, `path`, `status`, `live_sha256`) SELECT `id`, `time`, `token_id`, `method`, `path`, `status`, `live_sha256` FROM `audit_log`;
-- drop "audit_log" table after copying rows
DROP TABLE `audit_log`;
-- rename temporary table "new_audit_log" to "audit_log"
ALTER TABLE `new_audit_log` RENAME TO `audit_log`;
-- create index "auditlog_time" to table: "audit_log"
CREATE INDEX `auditlog_time` ON `audit_log` (`time`);
-- enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
