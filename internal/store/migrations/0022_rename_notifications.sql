-- DBOS keeps its own table "notifications" in mooring.db; renaming keeps the rows.
ALTER TABLE `notifications` RENAME TO `mooring_notifications`;
