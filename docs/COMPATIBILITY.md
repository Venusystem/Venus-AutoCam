# Capability matrix — do not confuse interface with hardware support

| Function | Implementation | Evidence / limitation |
|---|---|---|
| TCP reachability | Source implemented | Probe configured port; not proof camera recording. |
| ISAPI device information | Unauthenticated HTTP XML validation | Mock endpoint supported; 401/403 UNKNOWN; real Hikvision authentication pending. |
| Hikvision channel status / storage / recording | Interface and disabled metadata candidates | No response parser, model-specific endpoint or authentication test; NOT_SUPPORTED if enabled. |
| ONVIF | Adapter interface | WS-Discovery, SOAP auth and media profile acquisition not implemented. |
| RTSP | FFprobe frame check, process deadline | Only credential-free RTSP; no continuous streaming; actual frame check unverified. |
| Frozen/obstructed image | Not implemented | Needs sampling, heuristics and false-positive UAT. |
| Edge state/outbox | SQLite source implemented | Atomic state transition and sequence; test supplied but not executed. |
| Cloud ingest | PostgreSQL source implemented | Token-hash auth, per-agent idempotence, latest sequence guard and tenant-filtered read. |
| Parent incident suppression | Source implemented | Notifications deferred while parent connectivity is FAIL or agent stale; incidents remain visible. Conservative: independently reachable cameras may also be deferred; refine per-check reachability. |
| Heartbeat | Source implemented | 30s edge heartbeat, 3 min stale threshold, 30s sweep plus alert delay. Cannot infer power vs Internet. |
| SMS | Generic HTTPS sender implementation | Provider-specific fields/auth, delivery receipts and pricing pending. HTTP 2xx means acceptance, not delivery. |
| Email | SMTP STARTTLS implementation | Provider credentials and real delivery test pending. |
| Windows | Service source + Inno template | Not built or tested on Windows; ACL-protected token file, not DPAPI. |
| React | Real API read-only dashboard source | No browser/build verification; no management UI or notification history screen. |
| Scale | Worker limits 32 TCP / 8 API / 4 video | 64-task synthetic test provided; real NVR/CPU/network benchmark pending. |
| Security | Scoped bearer tokens, HTTPS requirement, local video | Not hardened: no RLS, mTLS, RBAC, credential vault, signed binaries, retention, rate limiting or penetration test. |
