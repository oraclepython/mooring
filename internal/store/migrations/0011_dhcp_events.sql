-- create "dhcp_events" table
CREATE TABLE `dhcp_events` (`id` text NOT NULL, `seq` integer NOT NULL, `type` text NOT NULL, `time` datetime NOT NULL, `source` text NOT NULL DEFAULT (''), `ip` text NOT NULL DEFAULT (''), `mac` text NOT NULL DEFAULT (''), `name` text NOT NULL DEFAULT (''), `line` text NOT NULL DEFAULT (''), `detail` json NULL, `received_at` datetime NOT NULL, PRIMARY KEY (`id`));
-- create index "dhcpevent_time_id" to table: "dhcp_events"
CREATE INDEX `dhcpevent_time_id` ON `dhcp_events` (`time`, `id`);
-- create index "dhcpevent_type_time" to table: "dhcp_events"
CREATE INDEX `dhcpevent_type_time` ON `dhcp_events` (`type`, `time`);
-- create index "dhcpevent_ip" to table: "dhcp_events"
CREATE INDEX `dhcpevent_ip` ON `dhcp_events` (`ip`);
-- create "event_cursors" table
CREATE TABLE `event_cursors` (`id` text NOT NULL, `after` integer NOT NULL, `updated_at` datetime NOT NULL, PRIMARY KEY (`id`));
