-- add column "renames" to table: "draft_changes"
ALTER TABLE `draft_changes` ADD COLUMN `renames` json NULL;
