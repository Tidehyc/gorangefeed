-- 000016_add_consumer_group_to_consumed_events.up.sql
-- Isolate consumed_events per consumer group so fan-out events sharing one event_id
-- (e.g. interaction.liked consumed by both hot_rank and notifications) do not suppress
-- each other. Existing rows are backfilled in-place with DEFAULT 'legacy' and expire
-- naturally under the 7-day retention sweep (idx_consumed_at).

ALTER TABLE consumed_events
    ADD COLUMN consumer_group VARCHAR(64) NOT NULL DEFAULT 'legacy' AFTER event_id,
    DROP PRIMARY KEY,
    ADD PRIMARY KEY (event_id, consumer_group);
