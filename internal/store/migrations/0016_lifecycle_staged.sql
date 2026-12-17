-- create "lifecycle_staged" table
CREATE TABLE `lifecycle_staged` (`id` text NOT NULL, `etag` text NOT NULL, `ids` json NOT NULL, `names` json NOT NULL, `reasons` json NOT NULL, `days` integer NOT NULL, `staged_at` datetime NOT NULL, PRIMARY KEY (`id`));
