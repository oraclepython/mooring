-- create "audit_log" table
CREATE TABLE `audit_log` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `time` datetime NOT NULL, `token_id` text NOT NULL DEFAULT (''), `method` text NOT NULL, `path` text NOT NULL, `status` integer NOT NULL);
-- create index "auditlog_time" to table: "audit_log"
CREATE INDEX `auditlog_time` ON `audit_log` (`time`);
-- create "drafts" table
CREATE TABLE `drafts` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `base_revision_id` text NOT NULL, `head_revision_id` text NOT NULL, CONSTRAINT `drafts_revisions_base` FOREIGN KEY (`base_revision_id`) REFERENCES `revisions` (`id`) ON DELETE NO ACTION, CONSTRAINT `drafts_revisions_head` FOREIGN KEY (`head_revision_id`) REFERENCES `revisions` (`id`) ON DELETE NO ACTION);
-- create "draft_changes" table
CREATE TABLE `draft_changes` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `seq` integer NOT NULL, `method` text NOT NULL, `path` text NOT NULL, `summary` text NOT NULL DEFAULT (''), `result` text NOT NULL DEFAULT (''), `revision_id` text NOT NULL, CONSTRAINT `draft_changes_revisions_revision` FOREIGN KEY (`revision_id`) REFERENCES `revisions` (`id`) ON DELETE NO ACTION);
-- create index "draft_changes_seq_key" to table: "draft_changes"
CREATE UNIQUE INDEX `draft_changes_seq_key` ON `draft_changes` (`seq`);
-- create "revisions" table
CREATE TABLE `revisions` (`id` text NOT NULL, `parent_id` text NULL, `model` text NOT NULL, `model_version` integer NOT NULL, `rendered_sha256` text NOT NULL, `created_at` datetime NOT NULL, `cause` text NOT NULL, `summary` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- create index "revision_created_at" to table: "revisions"
CREATE INDEX `revision_created_at` ON `revisions` (`created_at`);
-- create "tokens" table
CREATE TABLE `tokens` (`id` text NOT NULL, `hash` blob NOT NULL, `created_at` datetime NOT NULL, PRIMARY KEY (`id`));
-- create index "tokens_hash_key" to table: "tokens"
CREATE UNIQUE INDEX `tokens_hash_key` ON `tokens` (`hash`);
