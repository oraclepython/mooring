-- add column "subject" to table: "operations"
ALTER TABLE `operations` ADD COLUMN `subject` text NOT NULL DEFAULT ('');
-- add column "finished_at" to table: "operations"
ALTER TABLE `operations` ADD COLUMN `finished_at` datetime NULL;
-- create index "operation_kind_subject" to table: "operations"
CREATE INDEX `operation_kind_subject` ON `operations` (`kind`, `subject`);
