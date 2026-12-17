-- Multi-tenant platform schema: identities, RBAC, lifecycle, notifications,
-- subscriptions, metadata and audit. Tenant isolation is enforced twice:
-- every query is company-filtered in Go, and tenant request transactions run
-- as role venus_tenant, which is subject to the row-level security below.

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'venus_tenant') THEN
    CREATE ROLE venus_tenant NOLOGIN NOBYPASSRLS;
  END IF;
END $$;

DO $$
BEGIN
  EXECUTE format('GRANT venus_tenant TO %I', current_user);
EXCEPTION WHEN others THEN
  RAISE NOTICE 'could not grant venus_tenant to %: %', current_user, SQLERRM;
END $$;

-- Companies -----------------------------------------------------------------
ALTER TABLE companies ALTER COLUMN viewer_hash DROP NOT NULL;
ALTER TABLE companies ADD COLUMN IF NOT EXISTS slug text UNIQUE;
ALTER TABLE companies ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active';
ALTER TABLE companies ADD COLUMN IF NOT EXISTS package_id text NOT NULL DEFAULT 'starter';
ALTER TABLE companies ADD COLUMN IF NOT EXISTS grace_until timestamptz;
ALTER TABLE companies ADD COLUMN IF NOT EXISTS branding jsonb NOT NULL DEFAULT '{}';
ALTER TABLE companies ADD COLUMN IF NOT EXISTS settings jsonb NOT NULL DEFAULT '{}';
ALTER TABLE companies ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE companies ADD CONSTRAINT companies_status_check CHECK (status IN ('active','grace','suspended'));

ALTER TABLE sites ADD COLUMN IF NOT EXISTS timezone text NOT NULL DEFAULT 'UTC';
ALTER TABLE sites ADD COLUMN IF NOT EXISTS address text NOT NULL DEFAULT '';
ALTER TABLE sites ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();

-- Agents --------------------------------------------------------------------
ALTER TABLE agents ALTER COLUMN token_hash DROP NOT NULL;
ALTER TABLE agents ALTER COLUMN last_seen DROP NOT NULL;
ALTER TABLE agents ALTER COLUMN last_seen DROP DEFAULT;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS name text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS version text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS hostname text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS prev_token_hash text UNIQUE;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS rotate_requested boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS revoked_at timestamptz;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS revoke_reason text NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS acked_seq bigint NOT NULL DEFAULT 0;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS heartbeat jsonb NOT NULL DEFAULT '{}';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS enrolled_at timestamptz;
ALTER TABLE agents ADD CONSTRAINT agents_status_check CHECK (status IN ('pending','active','revoked'));
UPDATE agents a SET acked_seq = COALESCE((SELECT max(seq) FROM inbox i WHERE i.agent_id = a.id), 0);

CREATE TABLE IF NOT EXISTS enrollment_codes (
  code_hash text PRIMARY KEY,
  company_id text NOT NULL REFERENCES companies(id),
  site_id text NOT NULL,
  agent_id text NOT NULL REFERENCES agents(id),
  created_by uuid,
  expires_at timestamptz NOT NULL,
  used_at timestamptz
);

CREATE TABLE IF NOT EXISTS agent_releases (
  version text PRIMARY KEY,
  url text NOT NULL,
  sha256 text NOT NULL,
  signature text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

-- Device state --------------------------------------------------------------
ALTER TABLE device_health ADD COLUMN IF NOT EXISTS company_id text;
UPDATE device_health h SET company_id = a.company_id FROM agents a WHERE a.id = h.agent_id AND h.company_id IS NULL;
ALTER TABLE device_health ALTER COLUMN company_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS device_health_company ON device_health(company_id);

CREATE TABLE IF NOT EXISTS devices (
  company_id text NOT NULL REFERENCES companies(id),
  agent_id text NOT NULL REFERENCES agents(id),
  device_id text NOT NULL,
  name text NOT NULL,
  kind text NOT NULL,
  parent_id text NOT NULL DEFAULT '',
  licensed boolean NOT NULL DEFAULT true,
  first_seen timestamptz NOT NULL DEFAULT now(),
  last_event_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (agent_id, device_id)
);
CREATE INDEX IF NOT EXISTS devices_company ON devices(company_id, kind);
INSERT INTO devices(company_id, agent_id, device_id, name, kind, parent_id)
  SELECT DISTINCT ON (agent_id, device_id) company_id, agent_id, device_id, name, kind, parent_id
  FROM device_health ORDER BY agent_id, device_id
ON CONFLICT DO NOTHING;

-- Identity and RBAC ---------------------------------------------------------
CREATE TABLE IF NOT EXISTS users (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email text NOT NULL UNIQUE CHECK (email = lower(email)),
  name text NOT NULL,
  password_hash text NOT NULL,
  platform_admin boolean NOT NULL DEFAULT false,
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  must_change_password boolean NOT NULL DEFAULT true,
  failed_logins int NOT NULL DEFAULT 0,
  locked_until timestamptz,
  last_login timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS roles (
  id text PRIMARY KEY,
  company_id text REFERENCES companies(id),
  name text NOT NULL,
  permissions text[] NOT NULL DEFAULT '{}',
  system boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS memberships (
  company_id text NOT NULL REFERENCES companies(id),
  user_id uuid NOT NULL REFERENCES users(id),
  role_id text NOT NULL REFERENCES roles(id),
  status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (company_id, user_id)
);
CREATE INDEX IF NOT EXISTS memberships_user ON memberships(user_id);

CREATE TABLE IF NOT EXISTS sessions (
  token_hash text PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users(id),
  company_id text REFERENCES companies(id),
  support_grant_id bigint,
  ip text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_user ON sessions(user_id);

CREATE TABLE IF NOT EXISTS support_grants (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  company_id text NOT NULL REFERENCES companies(id),
  granted_by uuid NOT NULL REFERENCES users(id),
  reason text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz
);

-- Incidents -----------------------------------------------------------------
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS company_id text;
UPDATE incidents i SET company_id = a.company_id FROM agents a WHERE a.id = i.agent_id AND i.company_id IS NULL;
ALTER TABLE incidents ALTER COLUMN company_id SET NOT NULL;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS state text NOT NULL DEFAULT 'suspected';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS severity text NOT NULL DEFAULT 'major';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS assignee_id uuid REFERENCES users(id);
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS acknowledged_at timestamptz;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS confirmed_at timestamptz;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS recovering_at timestamptz;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS suppressed boolean NOT NULL DEFAULT false;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS escalation_level int NOT NULL DEFAULT 0;
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS resolution_note text NOT NULL DEFAULT '';
UPDATE incidents SET state = CASE WHEN resolved_at IS NULL THEN 'confirmed' ELSE 'resolved' END,
  confirmed_at = started_at, escalation_level = 1 WHERE confirmed_at IS NULL;
ALTER TABLE incidents ADD CONSTRAINT incidents_state_check CHECK (state IN
  ('suspected','confirmed','acknowledged','assigned','maintenance','recovering','resolved'));
ALTER TABLE incidents ADD CONSTRAINT incidents_resolved_state CHECK ((state = 'resolved') = (resolved_at IS NOT NULL));
CREATE INDEX IF NOT EXISTS incidents_company ON incidents(company_id, id DESC);
CREATE INDEX IF NOT EXISTS incidents_open ON incidents(state) WHERE resolved_at IS NULL;

CREATE TABLE IF NOT EXISTS incident_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  company_id text NOT NULL REFERENCES companies(id),
  incident_id bigint NOT NULL REFERENCES incidents(id),
  at timestamptz NOT NULL DEFAULT now(),
  actor text NOT NULL,
  kind text NOT NULL,
  from_state text NOT NULL DEFAULT '',
  to_state text NOT NULL DEFAULT '',
  note text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS incident_events_incident ON incident_events(incident_id, id);

CREATE TABLE IF NOT EXISTS maintenance_windows (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  company_id text NOT NULL REFERENCES companies(id),
  site_id text,
  device_id text,
  starts_at timestamptz NOT NULL,
  ends_at timestamptz NOT NULL CHECK (ends_at > starts_at),
  reason text NOT NULL,
  created_by text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS maintenance_company ON maintenance_windows(company_id, ends_at);

-- Notifications -------------------------------------------------------------
ALTER TABLE recipients ADD COLUMN IF NOT EXISTS id bigint GENERATED ALWAYS AS IDENTITY;
ALTER TABLE recipients ADD COLUMN IF NOT EXISTS name text NOT NULL DEFAULT '';
ALTER TABLE recipients ADD COLUMN IF NOT EXISTS level int NOT NULL DEFAULT 1 CHECK (level BETWEEN 1 AND 5);
ALTER TABLE recipients ADD COLUMN IF NOT EXISTS min_severity text NOT NULL DEFAULT 'minor';
CREATE UNIQUE INDEX IF NOT EXISTS recipients_id ON recipients(id);

ALTER TABLE notifications ADD COLUMN IF NOT EXISTS company_id text;
UPDATE notifications n SET company_id = a.company_id FROM incidents i JOIN agents a ON a.id = i.agent_id
  WHERE i.id = n.incident_id AND n.company_id IS NULL;
ALTER TABLE notifications ALTER COLUMN company_id SET NOT NULL;
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS subject text NOT NULL DEFAULT '';
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS body text NOT NULL DEFAULT '';
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS dedupe_key text;
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS sent_at timestamptz;
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS delivered_at timestamptz;
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS provider_message_id text;
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS cost_micros bigint NOT NULL DEFAULT 0;
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS last_error text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS notifications_dedupe ON notifications(company_id, dedupe_key) WHERE dedupe_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS notifications_company ON notifications(company_id, id DESC);
CREATE INDEX IF NOT EXISTS notifications_provider ON notifications(provider_message_id) WHERE provider_message_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS inbox_items (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  company_id text NOT NULL REFERENCES companies(id),
  user_id uuid NOT NULL REFERENCES users(id),
  incident_id bigint REFERENCES incidents(id),
  title text NOT NULL,
  body text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  read_at timestamptz
);
CREATE INDEX IF NOT EXISTS inbox_user ON inbox_items(company_id, user_id, id DESC);

CREATE TABLE IF NOT EXISTS usage_counters (
  company_id text NOT NULL REFERENCES companies(id),
  month text NOT NULL,
  channel text NOT NULL,
  count int NOT NULL DEFAULT 0,
  cost_micros bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (company_id, month, channel)
);

-- Subscriptions and metadata ------------------------------------------------
CREATE TABLE IF NOT EXISTS packages (
  id text PRIMARY KEY,
  name text NOT NULL,
  limits jsonb NOT NULL,
  version int NOT NULL DEFAULT 1,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS metadata_documents (
  kind text NOT NULL,
  version int NOT NULL,
  body jsonb NOT NULL,
  checksum text NOT NULL,
  status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','active','retired')),
  created_by text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  activated_at timestamptz,
  PRIMARY KEY (kind, version)
);
CREATE UNIQUE INDEX IF NOT EXISTS metadata_one_active ON metadata_documents(kind) WHERE status = 'active';

-- Support and audit ---------------------------------------------------------
CREATE TABLE IF NOT EXISTS tickets (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  company_id text REFERENCES companies(id),
  subject text NOT NULL,
  body text NOT NULL DEFAULT '',
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','waiting','closed')),
  priority text NOT NULL DEFAULT 'normal' CHECK (priority IN ('low','normal','high','urgent')),
  notes jsonb NOT NULL DEFAULT '[]',
  created_by text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS audit_log (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  company_id text,
  actor_id uuid,
  actor text NOT NULL,
  action text NOT NULL,
  target text NOT NULL DEFAULT '',
  detail jsonb NOT NULL DEFAULT '{}',
  ip text NOT NULL DEFAULT '',
  at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS audit_company ON audit_log(company_id, id DESC);

-- Audit is append-only; only the retention job may delete, by setting venus.retention.
CREATE OR REPLACE FUNCTION audit_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' AND current_setting('venus.retention', true) = 'on' THEN
    RETURN OLD;
  END IF;
  RAISE EXCEPTION 'audit_log is append-only';
END $$;
DROP TRIGGER IF EXISTS audit_append_only ON audit_log;
CREATE TRIGGER audit_append_only BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION audit_append_only();

-- Row-level security ----------------------------------------------------------
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['sites','agents','device_health','devices','incidents','incident_events',
    'maintenance_windows','recipients','notifications','inbox_items','usage_counters','memberships',
    'support_grants','enrollment_codes','audit_log']
  LOOP
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('DROP POLICY IF EXISTS tenant_isolation ON %I', t);
    EXECUTE format($p$CREATE POLICY tenant_isolation ON %I
      USING (company_id = current_setting('venus.tenant', true))
      WITH CHECK (company_id = current_setting('venus.tenant', true))$p$, t);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %I TO venus_tenant', t);
  END LOOP;
END $$;

ALTER TABLE companies ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON companies;
CREATE POLICY tenant_isolation ON companies USING (id = current_setting('venus.tenant', true))
  WITH CHECK (id = current_setting('venus.tenant', true));
GRANT SELECT, UPDATE ON companies TO venus_tenant;

ALTER TABLE roles ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON roles;
CREATE POLICY tenant_isolation ON roles
  USING (company_id IS NULL OR company_id = current_setting('venus.tenant', true))
  WITH CHECK (company_id = current_setting('venus.tenant', true));
GRANT SELECT, INSERT, UPDATE ON roles TO venus_tenant;

-- Users are global identities; a tenant can only see users who are its members.
ALTER TABLE users ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_members ON users;
CREATE POLICY tenant_members ON users USING (EXISTS (
  SELECT 1 FROM memberships m WHERE m.user_id = users.id
    AND m.company_id = current_setting('venus.tenant', true)));
GRANT SELECT (id, email, name, status, last_login, platform_admin) ON users TO venus_tenant;

GRANT SELECT ON packages TO venus_tenant;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO venus_tenant;
