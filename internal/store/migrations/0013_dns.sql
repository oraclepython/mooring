-- create "dns_findings" table
CREATE TABLE `dns_findings` (`id` text NOT NULL, `zone` text NOT NULL, `name` text NOT NULL, `type` text NOT NULL, `value` text NOT NULL, `kind` text NOT NULL, `detail` text NOT NULL DEFAULT (''), `host_id` text NOT NULL DEFAULT (''), `first_seen` datetime NOT NULL, `last_seen` datetime NOT NULL, `resolved_at` datetime NULL, PRIMARY KEY (`id`));
-- create index "dnsfinding_zone_name_type_value_kind" to table: "dns_findings"
CREATE UNIQUE INDEX `dnsfinding_zone_name_type_value_kind` ON `dns_findings` (`zone`, `name`, `type`, `value`, `kind`);
-- create index "dnsfinding_last_seen_id" to table: "dns_findings"
CREATE INDEX `dnsfinding_last_seen_id` ON `dns_findings` (`last_seen`, `id`);
-- create index "dnsfinding_kind" to table: "dns_findings"
CREATE INDEX `dnsfinding_kind` ON `dns_findings` (`kind`);
-- create index "dnsfinding_resolved_at" to table: "dns_findings"
CREATE INDEX `dnsfinding_resolved_at` ON `dns_findings` (`resolved_at`);
-- create "dns_jobs" table
CREATE TABLE `dns_jobs` (`id` text NOT NULL, `kind` text NOT NULL, `target` text NOT NULL DEFAULT (''), `actor` text NOT NULL DEFAULT (''), `not_before` datetime NOT NULL, `created` datetime NOT NULL, `attempts` integer NOT NULL DEFAULT (0), `rev` integer NOT NULL DEFAULT (0), `last_error` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- create index "dnsjob_not_before" to table: "dns_jobs"
CREATE INDEX `dnsjob_not_before` ON `dns_jobs` (`not_before`);
-- create index "dnsjob_kind_target" to table: "dns_jobs"
CREATE UNIQUE INDEX `dnsjob_kind_target` ON `dns_jobs` (`kind`, `target`);
-- create "dns_owned" table
CREATE TABLE `dns_owned` (`id` text NOT NULL, `zone` text NOT NULL, `name` text NOT NULL, `type` text NOT NULL, `value` text NOT NULL, `host_id` text NOT NULL DEFAULT (''), PRIMARY KEY (`id`));
-- create index "dnsowned_zone" to table: "dns_owned"
CREATE INDEX `dnsowned_zone` ON `dns_owned` (`zone`);
