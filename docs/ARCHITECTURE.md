# Architecture
```mermaid
flowchart LR
  C[Hikvision cameras] --> N[NVR]
  C --> A[Go Windows agent]
  N --> A
  A --> S[(SQLite state and outbox)]
  A -->|outbound HTTPS heartbeat and events| P[Go cloud API]
  P --> D[(PostgreSQL)]
  D --> W[Incident and alert worker]
  W --> M[SMTP / SMS provider]
  U[React viewer] --> P
```

Metadata determines which protocol checks start, port/path, schedule, timeouts and thresholds. Each edge process owns 32 TCP, 8 API, 4 RTSP workers; queues are bounded, schedules staggered and same check cannot overlap. Agent writes check state and outbox in one transaction; it sends up to 100 events every 5 seconds and only deletes after success. Cloud inserts inbox dedupe and health/incident transitions atomically. Sequence identity is permanent per agent. Heartbeats are independent of the monitor scheduler but currently share the outbox network loop; stalled event transfer may delay heartbeat slightly.

Cloud uses company -> site -> agent -> devices (observed check rows). Agent and company viewer tokens are distinct, server-derived scopes; no trust in tenant IDs sent by agents. An incident is per agent/device/check, resolves only on confirmed PASS, not UNKNOWN. NVR connectivity and stale heartbeat suppress/defer child delivery while blocked; resolution before alert cancels stale notifications. Notifications are durable, retried five attempts; transport acceptance is at-least-once (ambiguous timeout or process crash can duplicate). Worker sends one due notification per two-second tick and uses locks, not intended for large fleet SLA. Keep one worker deployment in starter. No footage or credentials transmitted.

Database uses embedded idempotent initial migrations; before release introduce versioned, transactional upgrade tooling, triggers/RLS, retention, backup and restore. Local checks persist transitions rather than samples; dashboard dates are last transitions, not latest probe. UNKNOWN for unreachable site is based on last heartbeat. Unknown checks do not resolve incidents. Device inventory is observed rather than preprovisioned; audit and lifecycle management pending.

## API
- GET /healthz: DB readiness.
- POST /v1/agent/heartbeat: bearer agent token; no tenant IDs accepted.
- POST /v1/agent/events: bearer agent token; ordered array of <=100 events with seq, device_id, name, kind, parent_id, check_id, status, detail, at (RFC3339). HTTP 2xx acknowledges all.
- GET /v1/dashboard: bearer company viewer token; sites, observed checks, recent 100 incidents. Do not use viewer token for ingest.
- Bootstrap: CLI-only env-based identity provisioning, no token rotation or revoke UI.

## Production TODO
Secure Hikvision Digest/HTTPS and ONVIF WS-Security with local DPAPI credential vault; confirm per-model capabilities. Add local configuration UI, device registry, last-check timestamps and summaries, unverified-vs-health distinctions, RLS, user auth, signed updates, alert delivery receipts, escalations, maintenance windows, outage correlation, throttling, structured logs, retention, monitored service health, backup/restore, integration tests and security audit. Do not disable manufacturer authentication. No camera port exposure to Internet.
