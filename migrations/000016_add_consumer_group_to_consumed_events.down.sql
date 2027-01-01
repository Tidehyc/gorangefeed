-- 000016_add_consumer_group_to_consumed_events.down.sql
-- Rollback consumer_group column on consumed_events.
-- Deduplicate event_id rows across consumer groups first so restoring single-column
-- PRIMARY KEY (event_id) is idempotent and cannot fail with duplicate key error 1062.

DELETE c1 FROM consumed_events c1
INNER JOIN consumed_events c2
    ON c1.event_id = c2.event_id
   AND c1.consumer_group > c2.consumer_group;

ALTER TABLE consumed_events
    DROP PRIMARY KEY,
    DROP COLUMN consumer_group,
    ADD PRIMARY KEY (event_id);
