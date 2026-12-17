// Types mirroring docs/API_CONTRACT.md (v1). Keep in lockstep with the contract;
// any field added here must exist there first. All JSON is snake_case, times RFC3339 UTC.

export type ErrorCode =
  | 'unauthorized'
  | 'forbidden'
  | 'not_found'
  | 'invalid'
  | 'conflict'
  | 'limit_exceeded'
  | 'rate_limited'
  | 'suspended'
  | 'internal';

export type ErrorBody = { error: ErrorCode | string; message: string };
export type List<T> = { items: T[] };
export type Ok = { ok: true };

// ---- Auth & session -------------------------------------------------------
export type Branding = { display_name?: string; primary_color?: string; logo_url?: string };
export type CompanyStatus = 'active' | 'grace' | 'suspended';

export type Membership = { company_id: string; company_name: string; role_id: string; role_name: string };
export type MenuItem = { id: string; label: string; icon: string };

export type Me = {
  user: { id: string; email: string; name: string; platform_admin: boolean; must_change_password: boolean };
  memberships: Membership[];
  active_company: null | {
    id: string;
    name: string;
    status: CompanyStatus;
    branding: Branding;
    support_access: boolean;
  };
  permissions: string[];
  menu: MenuItem[];
};

export type LoginRequest = { email: string; password: string };
export type SwitchRequest = { company_id: string };
export type PasswordChangeRequest = { current_password: string; new_password: string };

// ---- Company-scoped -------------------------------------------------------
export type Health = 'healthy' | 'offline' | 'degraded' | 'unverified' | 'parent_unavailable' | 'unlicensed';
export type CheckStatus = 'PASS' | 'FAIL' | 'UNKNOWN' | 'NOT_SUPPORTED';
export type IncidentState =
  | 'suspected'
  | 'confirmed'
  | 'acknowledged'
  | 'assigned'
  | 'maintenance'
  | 'recovering'
  | 'resolved';
export type Severity = 'critical' | 'major' | 'minor' | 'info';

export type DashboardSummary = {
  cameras_total: number;
  cameras_healthy: number;
  cameras_offline: number;
  cameras_degraded: number;
  cameras_unverified: number;
  nvrs_online: number;
  nvrs_offline: number;
  sites_total: number;
  sites_reachable: number;
  recording_faults: number;
  storage_faults: number;
  active_incidents: number;
};

export type TrendPoint = { day: string; availability_pct: number | null; incidents_opened: number };

export type Dashboard = {
  summary: DashboardSummary;
  sites: Site[];
  devices: Device[];
  incidents: Incident[];
  trend: TrendPoint[];
  notifications: Notification[];
};

export type Site = {
  id: string;
  name: string;
  timezone: string;
  address: string;
  reachable: boolean;
  last_seen: string | null;
  agents: number;
};
export type SiteCreate = { id: string; name: string; timezone?: string; address?: string };
export type SiteUpdate = { name?: string; timezone?: string; address?: string };

export type AgentStatus = 'pending' | 'active' | 'revoked';
export type Agent = {
  id: string;
  site_id: string;
  name: string;
  status: AgentStatus;
  version: string;
  last_seen: string | null;
  reachable: boolean;
  queue_depth: number;
};
export type EnrollmentRequest = { site_id: string; name: string };
export type EnrollmentResponse = { agent_id: string; code: string; expires_at: string };
export type ReasonRequest = { reason: string };

export type Check = { check_id: string; status: CheckStatus; detail: string; at: string };
export type Device = {
  site_id: string;
  agent_id: string;
  device_id: string;
  name: string;
  kind: 'camera' | 'nvr';
  parent_id: string;
  health: Health;
  licensed: boolean;
  checks: Check[];
};

export type Incident = {
  id: number;
  site_id: string;
  agent_id: string;
  device_id: string;
  check_id: string;
  name: string;
  state: IncidentState;
  severity: Severity;
  assignee_id: string | null;
  assignee_name: string | null;
  started_at: string;
  confirmed_at: string | null;
  resolved_at: string | null;
  downtime_seconds: number;
  suppressed: boolean;
};
export type IncidentEvent = {
  at: string;
  actor: string;
  kind: string;
  from_state: string;
  to_state: string;
  note: string;
};
export type IncidentDetail = Incident & { events: IncidentEvent[] };
export type IncidentAction = 'acknowledge' | 'assign' | 'maintenance' | 'resolve' | 'note';
export type IncidentActionRequest = { action: IncidentAction; assignee_id?: string; note?: string };

export type Maintenance = {
  id: number;
  site_id: string | null;
  device_id: string | null;
  starts_at: string;
  ends_at: string;
  reason: string;
  created_by: string;
};
export type MaintenanceCreate = {
  site_id?: string;
  device_id?: string;
  starts_at: string;
  ends_at: string;
  reason: string;
};

export type Channel = 'email' | 'sms' | 'in_app';
export type Recipient = {
  id: number;
  channel: string;
  address: string;
  name: string;
  level: number;
  min_severity: string;
};
export type RecipientCreate = {
  channel: Channel;
  address: string;
  name: string;
  level: number;
  min_severity: Severity;
};

export type Notification = {
  id: number;
  incident_id: number | null; // null for digests and account notices
  event: string;
  channel: string;
  address: string;
  status: string;
  attempts: number;
  created_at: string;
  sent_at: string | null;
  delivered_at: string | null;
  cost_micros: number;
};

export type User = {
  id: string;
  email: string;
  name: string;
  role_id: string;
  role_name: string;
  status: string;
  last_login: string | null;
};
export type UserCreate = { email: string; name: string; role_id: string };
export type UserCreateResponse = { user_id: string; temporary_password?: string };
export type UserUpdate = { role_id?: string; status?: 'active' | 'disabled' };

export type Role = { id: string; name: string; system: boolean; permissions: string[] };
export type RoleWrite = { name: string; permissions: string[] };

export type AuditEntry = {
  id: number;
  at: string;
  actor: string;
  action: string;
  target: string;
  detail: object;
  ip: string;
};

export type PackageLimits = {
  cameras: number;
  nvrs: number;
  sites: number;
  users: number;
  sms_monthly: number;
  min_interval_seconds: number;
  retention_days: number;
  reports: boolean;
  features: string[];
};
export type Package = { id: string; name: string; limits: PackageLimits };
export type Usage = { cameras: number; nvrs: number; sites: number; users: number; sms_this_month: number };
export type Subscription = {
  package: Package;
  usage: Usage;
  status: CompanyStatus;
  grace_until: string | null;
};

export const REPORT_KINDS = [
  'daily-health',
  'camera-availability',
  'nvr-availability',
  'downtime',
  'recording-integrity',
  'technician-performance',
  'incident-resolution',
  'notification-usage',
  'monthly-health',
] as const;
export type ReportKind = (typeof REPORT_KINDS)[number];
export type ReportFormat = 'json' | 'csv' | 'xlsx' | 'pdf';
export type Report = {
  kind: ReportKind;
  title: string;
  from: string;
  to: string;
  columns: string[];
  rows: (string | number | null)[][];
};

export type SupportGrant = {
  id: number;
  granted_by: string;
  reason: string;
  created_at: string;
  expires_at: string;
  revoked_at: string | null;
};
export type SupportGrantCreate = { hours: number; reason: string };

/** In-app inbox item. The contract only says "in-app items for current user";
 * the UI reads these fields and tolerates absent ones. */
export type InboxItem = {
  id: number;
  incident_id?: number | null;
  title?: string;
  body?: string;
  severity?: Severity | string;
  created_at: string;
  read_at?: string | null;
};

// ---- Platform administration ---------------------------------------------
export type ProcessStats = { goroutines: number; heap_bytes: number; uptime_seconds: number };
export type AdminOverview = {
  companies: number;
  active_companies: number;
  suspended_companies: number;
  agents_total: number;
  agents_reachable: number;
  devices_total: number;
  open_incidents: number;
  notification_queue: number;
  sms_month: number;
  email_month: number;
  db_bytes: number;
  process: ProcessStats;
};
export type AdminCompany = {
  id: string;
  name: string;
  slug: string;
  status: CompanyStatus;
  package_id: string;
  grace_until: string | null;
  sites: number;
  agents: number;
  cameras: number;
  created_at: string;
};
export type AdminCompanyCreate = {
  id: string;
  name: string;
  slug?: string;
  package_id: string;
  admin_email: string;
  admin_name: string;
};
export type AdminCompanyCreateResponse = {
  company_id: string;
  admin_user_id: string;
  temporary_password?: string;
};
export type AdminStatusRequest = { status: CompanyStatus; reason: string; grace_days?: number };
export type AdminPackageRequest = { package_id: string };
export type AdminAgent = {
  id: string;
  company_id: string;
  site_id: string;
  status: AgentStatus;
  version: string;
  last_seen: string | null;
  reachable: boolean;
};
/** Contract: "per-company SMS/email counts and cost". Field names beyond these are rendered generically. */
export type AdminUsageRow = {
  company_id: string;
  company_name?: string;
  sms?: number;
  email?: number;
  cost_micros?: number;
  [key: string]: unknown;
};
export type TicketStatus = 'open' | 'pending' | 'resolved' | 'closed';
export type TicketPriority = 'low' | 'normal' | 'high' | 'urgent';
export type Ticket = {
  id: number;
  company_id: string;
  subject: string;
  status: string;
  priority: string;
  body: string;
  created_at: string;
  updated_at: string;
};
export type TicketCreate = { company_id: string; subject: string; priority: string; body: string };
export type TicketUpdate = { status?: string; priority?: string; note?: string };

export const METADATA_KINDS = ['profiles', 'permissions', 'policies'] as const;
export type MetadataKind = (typeof METADATA_KINDS)[number];
/** Contract lists "versions"; the UI expects at least version + status and optional body. */
export type MetadataVersion = {
  version: number;
  status: string; // 'draft' | 'active' | 'superseded'
  created_at?: string;
  created_by?: string;
  activated_at?: string | null;
  body?: unknown;
};
