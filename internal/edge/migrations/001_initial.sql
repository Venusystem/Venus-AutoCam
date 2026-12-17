-- v0.1 schema. IF NOT EXISTS keeps it safe on databases created before
-- schema_version existed; their data is preserved.
CREATE TABLE IF NOT EXISTS check_state(device_id TEXT NOT NULL,check_id TEXT NOT NULL,state TEXT NOT NULL,PRIMARY KEY(device_id,check_id));
CREATE TABLE IF NOT EXISTS outbox(seq INTEGER PRIMARY KEY AUTOINCREMENT,payload TEXT NOT NULL);
