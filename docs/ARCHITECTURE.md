# Architecture

```mermaid
flowchart LR
  subgraph Customer site (LAN only)
    C[IP cameras] --> N[NVR / DVR]
    C -->|TCP / RTSP / ONVIF| A[Go Windows agent]
    N -->|ISAPI Digest| A
    A --> S[(SQLite: state, outbox, kv)]
    V[(DPAPI vault: device credentials)] --> A
  end
  A -->|outbound HTTPS only: enroll, heartbeat, events, rotate, update| P[Go cloud API]
  P --> D[(PostgreSQL + RLS)]
  W[Lifecycle + notification worker] --> D
  W --> M[SMTP / SMS gateway / in-app]
  U[React app: company portal + ATOVA admin portal] -->|cookie session| P
```

Hierarchy: **Platform → Company → Site → Agent → NVR/DVR → Camera.** Cameras are
never exposed to the internet; footage, stream URLs and camera credentials stay on
the site. Only health transitions (PASS/FAIL/UNKNOWN/NOT_SUPPORTED + short detail)
leave the site.

## Tenant isolation (defence in depth)
1. Identity is server-derived: browser sessions (HttpOnly cookie → user → active
   company membership) and agent tokens (hash → agent → company). Clients never
   supply a company ID for tenant routes.
2. Every tenant query filters by company in Go.
3. Every tenant request runs in `tenantTx`: `SET LOCAL ROLE venus_tenant` +
   `venus.tenant` setting. `venus_tenant` has `NOBYPASSRLS`, and every tenant table
   has a row-level-security policy, so an unfiltered query or cross-tenant insert
   fails (tested in `TestRowLevelSecurityBlocksUnfilteredQueries`).
4. Platform scope (`platformTx`, no RLS) is used only for authentication lookups,
   background workers, user identity creation and audited super-admin endpoints.
5. `TestTenantIsolationEveryRoute` calls every company GET route (and all report
   kinds) as company A and asserts company B markers never appear, then attempts
   every mutation against company B objects.

Super administrators cannot see customer detail unless a company administrator
issues a time-limited support grant; access is read-only and every request is
written to the customer's audit log. The audit log is append-only (trigger).

## Metadata
Embedded defaults in `internal/meta/defaults` are seeded as version 1 and can be
replaced by validated, versioned documents through `/v1/admin/metadata/{kind}`:
- `permissions`: permissions, system roles, sidebar menu
- `policies`: severity rules, confirmation delays, recovery hold, escalation,
  rate limits, retention, notification templates, heartbeat staleness
- `profiles`: device profiles (validated with the agent's rules; distribution to
  agents is **not** automated yet — agents still read `metadata/profiles.json`)
- packages: `/v1/admin/packages` (limits for cameras, NVRs, sites, users, SMS,
  monitoring interval, retention, reports, features)

## Incident lifecycle
`suspected → confirmed → acknowledged → assigned → (maintenance) → recovering → resolved`
- Agent applies per-check failure/recovery thresholds; cloud opens *suspected* on FAIL.
- Worker confirms after `confirm_after_seconds[severity]` unless: an active
  maintenance window covers it (→ maintenance), or the site heartbeat is stale or
  the parent NVR's connectivity is FAIL (→ stays suspected, `suppressed=true`).
  This prevents camera alert floods behind a failed NVR while still alerting an
  independent camera fault after the NVR recovers.
- PASS on a suspected incident resolves silently; otherwise → recovering, then
  resolved after `recovery_hold_seconds` unless the fault returns (relapse).
- Site heartbeat stale → confirmed `@agent/heartbeat` incident ("site unreachable").
- UNKNOWN and NOT_SUPPORTED never open or resolve incidents.
- Escalation: unacknowledged confirmed incidents notify recipients of level N after
  the company (or platform) escalation step elapses.
- Every transition is an `incident_events` row; downtime = resolved − started.

## Notifications
Durable rows rendered from templates at enqueue time, deduplicated by key,
delivered one per transaction with `FOR UPDATE SKIP LOCKED`, retried with
exponential backoff (5 attempts), rate-limited per company/channel/hour, SMS
limited by package allowance (customer is told when exhausted), cost and usage
counted per month, provider receipts via webhook. Pending alerts for incidents
that resolve first are cancelled. Delivery is at-least-once: a provider timeout
after acceptance can duplicate a message.

## Subscriptions
Limits are enforced in the backend: sites and users on creation; cameras/NVRs on
first report (devices beyond the limit are stored and shown as `unlicensed`, do
not raise incidents, and trigger a customer notice). Grace → suspended transition
is automatic with customer notices. A suspended company's agents get HTTP 403
`suspended` and keep buffering locally; heartbeats are still recorded.

## Agent ↔ cloud
Agent writes check state and outbox atomically in SQLite and sends ordered
batches (≤100). Cloud keeps a per-agent high-water mark (`acked_seq`) so replays
are idempotent. Enrollment uses a single-use 24 h code; tokens are rotated on
request with overlap until first use of the new token; revocation is immediate.
Release manifests are accepted only with a valid ed25519 signature.

## Known limits (see docs/COMPATIBILITY.md and docs/RELEASE_GATES.md)
- Single worker replica recommended; the in-process rate limiter is per replica.
- Monitoring frequency limits from packages are not pushed to agents yet.
- Trend availability uses connectivity incident downtime over the *current*
  licensed camera count — an estimate, not a per-sample measurement.
- No MFA, no SSO, no per-company subdomain routing in the API (the web tier can
  route subdomains; the session decides the company).
