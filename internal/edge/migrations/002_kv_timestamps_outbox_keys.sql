-- Agent identity / token metadata (never the token itself) and status.
CREATE TABLE kv(key TEXT PRIMARY KEY, value TEXT NOT NULL);

-- Last-check timestamps and latest detail per check.
ALTER TABLE check_state ADD COLUMN last_checked_at TEXT;
ALTER TABLE check_state ADD COLUMN last_changed_at TEXT;
ALTER TABLE check_state ADD COLUMN detail TEXT NOT NULL DEFAULT '';

-- Queryable keys for compaction; backfilled from existing payloads.
ALTER TABLE outbox ADD COLUMN device_id TEXT;
ALTER TABLE outbox ADD COLUMN check_id TEXT;
ALTER TABLE outbox ADD COLUMN status TEXT;
UPDATE outbox SET
  device_id = json_extract(payload, '$.device_id'),
  check_id = json_extract(payload, '$.check_id'),
  status = json_extract(payload, '$.status')
WHERE device_id IS NULL;
CREATE INDEX outbox_device_check ON outbox(device_id, check_id, seq);
