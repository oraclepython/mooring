-- disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- create "new_event_cursors" table
CREATE TABLE `new_event_cursors` (`id` text NOT NULL, `after` integer NOT NULL, `epoch` text NOT NULL DEFAULT (''), `updated_at` datetime NOT NULL, PRIMARY KEY (`id`));
-- copy rows from old table "event_cursors" to new temporary table "new_event_cursors"
INSERT INTO `new_event_cursors` (`id`, `after`, `updated_at`) SELECT `id`, `after`, `updated_at` FROM `event_cursors`;
-- drop "event_cursors" table after copying rows
DROP TABLE `event_cursors`;
-- rename temporary table "new_event_cursors" to "event_cursors"
ALTER TABLE `new_event_cursors` RENAME TO `event_cursors`;
-- enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
