# Capability matrix — do not confuse interface with hardware support

| Function | Implementation | Evidence / limitation |
|---|---|---|
| TCP reachability | Source implemented | Probe configured port; not proof camera recording. |
| ISAPI device information | HTTP Digest (RFC 7616 MD5/SHA-256, -sess, qop=auth, nonce reuse, stale) via vault credential; optional HTTPS with CA file + SHA-256 pin; 1 MiB body limit; no redirects; 10-min backoff after auth failure | Digest maths checked against RFC 7616 vectors; handshake tested against in-process verifier and interoperates with curl --digest. **No real Hikvision device or firmware tested.** Auth failure/TLS/unsupported = UNKNOWN/NOT_SUPPORTED. |
| Hikvision NVR channel status | `hikvision-channel-status`: InputProxy/channels/status parsed by local name (any namespace); camera uses parent NVR + Channel; NVR gets summary | Parser built from RaCM spec value list (`chanDetectResult`) and synthetic fixtures only. Channel-ID numbering on hybrid DVRs unverified. Disabled in profiles. |
| Hikvision storage (HDD) | `hikvision-disk-health`: ok/idle = PASS; error/smartFailed/offline/notexist/mismatch/unformatted = FAIL; repairing/formatting/undocumented = UNKNOWN; free space never fails | Status vocabulary from spec (open-ended list); semantics of each value on real firmware unverified; NAS/eSATA arrays not evaluated. Disabled in profiles. |
| Hikvision recording verification | `recording-search`: POST ContentMgmt/search (CMSearchDescription, track `<channel>01`, `//recordType.meta.std-cgi.com`) for the freshness window; PASS only when a segment ends inside the window | Synthetic fixtures + simulator only. Device time-zone semantics (UTC vs local with `Z`) unverified — `device_tz` option provided. Sub-stream/ANR/event-only recording not distinguished. Disabled in profiles. |
| Video loss | `video-loss` always NOT_SUPPORTED | No pollable, documented status resource confirmed; alert stream would require continuous ingestion. |
| ONVIF | `onvif` check: GetSystemDateAndTime clock sync + GetDeviceInformation with WS-Security UsernameToken PasswordDigest (HTTP Digest also answered); GetServices/GetCapabilities client; WS-Discovery probe in `cmd/discover` only | Tested against in-process SOAP server that verifies the digest, and a unicast UDP responder. No real ONVIF device; media profile/stream URI acquisition not implemented. Disabled in profiles. |
| RTSP | FFprobe decoded-frame check; credentials from vault injected as URL userinfo (never in config/logs/details; stderr discarded) | ffprobe has no non-argv credential input: password is visible in the child command line to same-account/admin processes on Windows and via /proc on Linux for the probe duration. Not run against a real stream. |
| Frozen image | `frozen-video`: ffmpeg grabs 2 grayscale 160x90 frames `gap` apart (`-fps_mode vfr`, ffmpeg >= 5.1), mean absolute difference < threshold = FAIL | Comparison unit-tested; frame grab tested on generated lavfi files (moving vs static). Static scenes can false-positive; default disabled, needs per-scene UAT. Obstruction/tamper detection not implemented. Scheduler currently routes it to the API lane (monitor change needed). |
| Credential vault | `internal/vault`: Windows DPAPI current-user scope (service account), per-entry, ref-bound entropy; non-Windows AES-256-GCM with 0600 key file (development only); atomic writes; redacted formatting | Round-trip/tamper/missing-ref tests run on Linux (AES). DPAPI code cross-compiles but has **not been executed on Windows**; entries must be written as the service account. |
| Discovery / bulk import | `cmd/discover`: ONVIF WS-Discovery, TCP scan (max /22, private ranges unless -allow-public), ISAPI deviceInfo + channel list to config entries, CSV import with validation | Tested on loopback and simulator only. Generated RTSP paths are conventional and unverified. |
| Simulator | Loopback-only Digest ISAPI recorder emulation with fault control endpoint; legacy open mock unchanged | Emulation mirrors our own understanding of ISAPI; passing against it is not evidence of device compatibility. |
| Edge state/outbox | SQLite source implemented | Atomic state transition and sequence; test supplied but not executed. |
| Cloud ingest | PostgreSQL source implemented | Token-hash auth, per-agent idempotence, latest sequence guard and tenant-filtered read. |
| Parent incident suppression | Source implemented | Notifications deferred while parent connectivity is FAIL or agent stale; incidents remain visible. Conservative: independently reachable cameras may also be deferred; refine per-check reachability. |
| Heartbeat | Source implemented | 30s edge heartbeat, 3 min stale threshold, 30s sweep plus alert delay. Cannot infer power vs Internet. |
| SMS | Generic HTTPS sender implementation | Provider-specific fields/auth, delivery receipts and pricing pending. HTTP 2xx means acceptance, not delivery. |
| Email | SMTP STARTTLS implementation | Provider credentials and real delivery test pending. |
| Windows | Service source + Inno template | Not built or tested on Windows; ACL-protected token file, not DPAPI. |
| React | Real API read-only dashboard source | No browser/build verification; no management UI or notification history screen. |
| Scale | Worker limits 32 TCP / 8 API / 4 video | 64-task synthetic test provided; real NVR/CPU/network benchmark pending. |
| Security | Scoped bearer tokens, HTTPS requirement, local video | Not hardened: no RLS, mTLS, RBAC, signed binaries (credential vault implemented, Windows execution unverified), retention, rate limiting or penetration test. |

**Hikvision/ONVIF/vault status (Workstream B):** the rows above describe adapter code in
`internal/checks/**`, `internal/vault`, `cmd/discover` and `cmd/simulator`. Until
`internal/edge` constructs `checks.Adapter` with `Creds`, `Devices`, `TLS` and `Sessions`,
authenticated checks in a running agent report UNKNOWN ("Credential vault not configured").
No Hikvision model or firmware has been tested; every new check stays disabled in the
production profiles until hardware UAT. Check types and options: `internal/checks/README.md`.
