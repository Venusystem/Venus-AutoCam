# Venus Guard API contract (v1)

This is the coordination contract between workstreams. Change it only with a
matching backend change and test. All JSON uses snake_case. Times are RFC3339 UTC.

## Conventions
- Browser sessions: `POST /v1/auth/login` sets an `HttpOnly; Secure; SameSite=Strict`
  cookie `vg_session`. Every non-GET browser request must send header
  `X-Venus-CSRF: 1` (rejected with 403 otherwise).
- Tenant scope is derived from the session's *active company* on the server.
  Clients never send a company ID for tenant-scoped routes.
- Errors: HTTP status + `{"error":"<code>","message":"<human text>"}`.
  Codes: `unauthorized`, `forbidden`, `not_found`, `invalid`, `conflict`,
  `limit_exceeded`, `rate_limited`, `suspended`, `internal`.
- Lists return `{"items":[...]}`.
- Permission strings are listed in `metadata/permissions.json`.

## Auth & session
| Method | Path | Body | Response |
|---|---|---|---|
| POST | /v1/auth/login | `{email,password}` | `Me` |
| POST | /v1/auth/logout | – | `{ok:true}` |
| GET | /v1/me | – | `Me` |
| POST | /v1/auth/switch | `{company_id}` | `Me` |
| POST | /v1/auth/password | `{current_password,new_password}` | `{ok:true}` |

```ts
type Me = {
  user: {id:string; email:string; name:string; platform_admin:boolean; must_change_password:boolean};
  memberships: {company_id:string; company_name:string; role_id:string; role_name:string}[];
  active_company: null | {id:string; name:string; status:'active'|'grace'|'suspended'; branding:Branding; support_access:boolean};
  permissions: string[];            // effective permissions in active company
  menu: {id:string; label:string; icon:string}[];  // sidebar, filtered by permission
};
type Branding = {display_name?:string; primary_color?:string; logo_url?:string};
```

## Company-scoped (require session + active company + permission)
| Method | Path | Permission | Notes |
|---|---|---|---|
| GET | /v1/dashboard | dashboard.view | `Dashboard` |
| GET | /v1/sites | sites.view | `Site[]` |
| POST | /v1/sites | sites.manage | `{id,name,timezone?,address?}`; subscription-limited |
| PATCH | /v1/sites/{id} | sites.manage | `{name?,timezone?,address?}` |
| GET | /v1/agents | agents.view | `Agent[]` |
| POST | /v1/agents/enrollment | agents.manage | `{site_id,name}` → `{agent_id,code,expires_at}` code shown once |
| POST | /v1/agents/{id}/revoke | agents.manage | `{reason}` |
| GET | /v1/devices | devices.view | `Device[]` |
| GET | /v1/incidents?state=open|all&site= | incidents.view | `Incident[]` (max 500) |
| GET | /v1/incidents/{id} | incidents.view | `Incident & {events: IncidentEvent[]}` |
| POST | /v1/incidents/{id}/actions | incidents.manage | `{action:'acknowledge'|'assign'|'maintenance'|'resolve'|'note', assignee_id?, note?}` |
| GET | /v1/maintenance | maintenance.view | `Maintenance[]` |
| POST | /v1/maintenance | maintenance.manage | `{site_id?,device_id?,starts_at,ends_at,reason}` |
| DELETE | /v1/maintenance/{id} | maintenance.manage | |
| GET | /v1/recipients | notifications.manage | `Recipient[]` |
| POST | /v1/recipients | notifications.manage | `{channel:'email'|'sms'|'in_app',address,name,level,min_severity}` |
| DELETE | /v1/recipients/{id} | notifications.manage | |
| GET | /v1/notifications | notifications.view | `Notification[]` (latest 500) |
| GET | /v1/inbox | dashboard.view | in-app items for current user |
| POST | /v1/inbox/{id}/read | dashboard.view | |
| GET | /v1/users | users.view | `User[]` |
| POST | /v1/users | users.manage | `{email,name,role_id}` → `{user_id,temporary_password?}` (password only for new accounts) |
| PATCH | /v1/users/{id} | users.manage | `{role_id?,status?:'active'|'disabled'}` |
| GET | /v1/roles | users.view | `Role[]` |
| POST | /v1/roles | roles.manage | `{name,permissions[]}` |
| PUT | /v1/roles/{id} | roles.manage | `{name,permissions[]}` (system roles immutable) |
| GET | /v1/audit | audit.view | `AuditEntry[]` (latest 500) |
| GET | /v1/subscription | subscription.view | `{package:Package, usage:Usage, status, grace_until}` |
| GET | /v1/reports/{kind}?from=&to=&format=json|csv|xlsx|pdf | reports.view | kinds below |
| GET | /v1/support-grants | company.manage | `SupportGrant[]` |
| POST | /v1/support-grants | company.manage | `{hours (1-72), reason}` |
| DELETE | /v1/support-grants/{id} | company.manage | revoke |
| PUT | /v1/company/branding | company.manage | `Branding` |
| GET | /v1/company/settings | company.manage | `{digest:'off'|'daily'|'weekly', escalation:{level,after_minutes}[]}` |
| PUT | /v1/company/settings | company.manage | same shape; escalation levels consecutive from 2, increasing minutes |

Report kinds: `daily-health`, `camera-availability`, `nvr-availability`,
`downtime`, `recording-integrity`, `technician-performance`,
`incident-resolution`, `notification-usage`, `monthly-health`.
JSON report shape: `{kind,title,from,to,columns:string[],rows:(string|number|null)[][]}`.

```ts
type Dashboard = {
  summary: {cameras_total:number; cameras_healthy:number; cameras_offline:number; cameras_degraded:number;
            cameras_unverified:number; nvrs_online:number; nvrs_offline:number; sites_total:number;
            sites_reachable:number; recording_faults:number; storage_faults:number; active_incidents:number};
  sites: Site[]; devices: Device[]; incidents: Incident[];
  trend: {day:string; availability_pct:number|null; incidents_opened:number}[]; // last 30 days
  notifications: Notification[]; // latest 20
};
type Site = {id:string; name:string; timezone:string; address:string; reachable:boolean; last_seen:string|null; agents:number};
type Agent = {id:string; site_id:string; name:string; status:'pending'|'active'|'revoked'; version:string; last_seen:string|null; reachable:boolean; queue_depth:number};
type Check = {check_id:string; status:'PASS'|'FAIL'|'UNKNOWN'|'NOT_SUPPORTED'; detail:string; at:string};
type Device = {site_id:string; agent_id:string; device_id:string; name:string; kind:'camera'|'nvr'; parent_id:string;
               health:'healthy'|'offline'|'degraded'|'unverified'|'parent_unavailable'|'unlicensed'; licensed:boolean; checks:Check[]};
// healthy = no FAIL/UNKNOWN and at least one non-connectivity check PASSed; NOT_SUPPORTED does not block it.
type Incident = {id:number; site_id:string; agent_id:string; device_id:string; check_id:string; name:string;
                 state:'suspected'|'confirmed'|'acknowledged'|'assigned'|'maintenance'|'recovering'|'resolved';
                 severity:'critical'|'major'|'minor'|'info'; assignee_id:string|null; assignee_name:string|null;
                 started_at:string; confirmed_at:string|null; resolved_at:string|null; downtime_seconds:number; suppressed:boolean};
type IncidentEvent = {at:string; actor:string; kind:string; from_state:string; to_state:string; note:string};
type Maintenance = {id:number; site_id:string|null; device_id:string|null; starts_at:string; ends_at:string; reason:string; created_by:string};
type Recipient = {id:number; channel:string; address:string; name:string; level:number; min_severity:string};
type Notification = {id:number; incident_id:number; event:string; channel:string; address:string; status:string;
                     attempts:number; created_at:string; sent_at:string|null; delivered_at:string|null; cost_micros:number};
type User = {id:string; email:string; name:string; role_id:string; role_name:string; status:string; last_login:string|null};
type Role = {id:string; name:string; system:boolean; permissions:string[]};
type AuditEntry = {id:number; at:string; actor:string; action:string; target:string; detail:object; ip:string};
type Package = {id:string; name:string; limits:{cameras:number; nvrs:number; sites:number; users:number; sms_monthly:number;
                min_interval_seconds:number; retention_days:number; reports:boolean; features:string[]}};
type Usage = {cameras:number; nvrs:number; sites:number; users:number; sms_this_month:number};
type SupportGrant = {id:number; granted_by:string; reason:string; created_at:string; expires_at:string; revoked_at:string|null};
```

## Platform administration (`platform_admin` users only; every call audited)
| Method | Path | Notes |
|---|---|---|
| GET | /v1/admin/overview | `{companies, active_companies, suspended_companies, agents_total, agents_reachable, devices_total, open_incidents, notification_queue, sms_month, email_month, db_bytes, process:{goroutines,heap_bytes,uptime_seconds}}` |
| GET | /v1/admin/companies | `{id,name,slug,status,package_id,grace_until,sites,agents,cameras,created_at}[]` (no device/incident detail) |
| POST | /v1/admin/companies | `{id,name,slug?,package_id,admin_email,admin_name}` → `{company_id,admin_user_id,temporary_password?}` |
| POST | /v1/admin/companies/{id}/status | `{status:'active'|'grace'|'suspended', reason, grace_days?}` |
| PUT | /v1/admin/companies/{id}/package | `{package_id}` |
| GET/POST | /v1/admin/packages | `Package` (POST upserts new version) |
| GET | /v1/admin/agents | `{id,company_id,site_id,status,version,last_seen,reachable}[]` |
| POST | /v1/admin/agents/{id}/revoke | `{reason}` |
| GET | /v1/admin/usage?month=YYYY-MM | per-company SMS/email counts and cost |
| GET | /v1/admin/audit | platform audit log |
| GET/POST | /v1/admin/tickets | `{id,company_id,subject,status,priority,body,created_at,updated_at}` |
| PATCH | /v1/admin/tickets/{id} | `{status?,priority?,note?}` |
| GET | /v1/admin/metadata/{kind} | versions of `profiles|permissions|policies` |
| POST | /v1/admin/metadata/{kind} | `{body}` → validates, stores as draft version |
| POST | /v1/admin/metadata/{kind}/{version}/activate | validated activation |
| GET/POST | /v1/admin/releases | agent releases; POST `{version,url,sha256,signature}` is rejected unless the ed25519 signature verifies against UPDATE_SIGNING_PUBLIC_KEY |
| POST | /v1/admin/companies/{id}/access | requires an active customer-issued support grant; switches session into the company with `support_access=true` |

## Provider callbacks
| Method | Path | Notes |
|---|---|---|
| POST | /v1/providers/sms/receipt | header `X-Venus-Webhook-Secret` = SMS_WEBHOOK_SECRET; body `{message_id,status:'delivered'|'failed'|'undelivered'|'expired',cost_micros?}` |

Notification statuses: `pending, sent, delivered, undelivered, failed, cancelled, rate_limited, quota_exceeded, not_configured`.
`Usage` also contains `unlicensed_devices` (devices reported beyond the package limit; visible but not alerted).

## Agent protocol (bearer agent token, never a session)
| Method | Path | Body | Response |
|---|---|---|---|
| POST | /v1/agent/enroll | `{code, hostname, version}` (no auth; code is single-use, 24h) | `{agent_id, token}` |
| POST | /v1/agent/heartbeat | `{version, uptime_seconds, queue_depth, devices, checks, max_check_lag_seconds, heap_bytes}` (empty body accepted) | `{ok:true, rotate:boolean, policy_version:number}` |
| POST | /v1/agent/events | ordered array (≤100) of Event, unchanged from v0.1 | `{ok:true}` |
| POST | /v1/agent/rotate | – | `{token}`; old token stays valid until the new one is first used |
| GET | /v1/agent/update | – | `{version, url, sha256, signature}` or 204; signature is ed25519 over `version\nsha256` |

Event: `{seq, device_id, name, kind:'camera'|'nvr', parent_id?, check_id, status:'PASS'|'FAIL'|'UNKNOWN'|'NOT_SUPPORTED', detail, at}`.
Cloud responses: 401 invalid/revoked token, 403 `suspended` company (agent must keep
monitoring and buffering locally), 429 rate limited (retry with backoff).
