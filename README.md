# Venus Guard — CCTV & Infrastructure Monitoring
**ATOVA Technologies Ltd · v0.1.0 engineering starter · December 2026**

Multi-tenant, multi-site CCTV infrastructure monitoring for 64+ Hikvision IP cameras per site. One Go edge agent per site, persistent SQLite state/outbox, PostgreSQL cloud API, React/TypeScript health dashboard, SMS and SMTP alert adapters. No continuous footage is uploaded.

**Status:** source starter, not a production release. Read [compatibility](docs/COMPATIBILITY.md) and [validation](docs/VALIDATION.md) before installing at customer sites. Actual Hikvision credentials, recording, disk and channel-state integrations are not complete.

## Quick start (development PC)
Prerequisites: Go 1.23+, Docker Compose, optionally Python 3, Node 22, FFprobe. Open a terminal at this repository root.
1. Copy `.env.example` to `.env`. Generate three distinct secrets. In PowerShell use this command once per secret:
   ```powershell
   [Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
   ```
   PowerShell 7 required for this command; alternatively use an OS password generator. Fill POSTGRES_PASSWORD, VENUS_AGENT_TOKEN and VENUS_VIEWER_TOKEN. Add test recipient info only when you intend real alerts.
2. Run `docker compose --profile setup run --rm bootstrap` (provisions DB identities). Then `docker compose up --build -d cloud web`.
3. Open http://127.0.0.1:3000 and enter the viewer token from .env. API is exposed only on loopback.
4. In a new terminal, `go mod tidy` (also generates go.sum), then `go run ./cmd/simulator`.
5. Copy agent.example.json to agent.local.json or run `python scripts/generate-sim-config.py --cameras 64` (refuses overwrite).
6. PowerShell: `$env:VENUS_AGENT_TOKEN = Read-Host "Agent token"`; then `go run ./cmd/agent -config agent.local.json`. In bash: `read -rs VENUS_AGENT_TOKEN; export VENUS_AGENT_TOKEN; go run ./cmd/agent -config agent.local.json`.
7. Wait for initial health transitions. Stop the simulator; observe failures after thresholds and one NVR connectivity incident, with child notifications deferred. Restart to see recovery. Simulator has no video stream and all logical cameras share one listener, so this is not a real 64-camera performance benchmark.
8. Stop agent with Ctrl+C. `docker compose down` retains the database. **Do not add -v** unless you deliberately intend to destroy development data.

### Real devices
Edit authorized device IP addresses and relevant profiles in agent.local.json. The example uses a mock. For Hikvision use hikvision-nvr or hikvision-camera and adjust TCP port (typically chosen based on the installation, not guaranteed). TCP availability does NOT prove video or recording health. Enable RTSP only for an authorized, credential-free test stream; never weaken real camera authentication to use this starter. FFprobe is separate and must be installed on PATH or set to an absolute path in config. Tested manufacturer models: none.

### Multiple sites
Run bootstrap again with the same company ID and viewer token, a distinct site ID, unique globally scoped agent ID and a fresh high-entropy agent token. For a second company, use distinct company, viewer, site/agent identities. Provisioning runs only in CLI/Compose setup, not through a public endpoint. Configure each agent independently. Do not reuse agent IDs after wiping SQLite; its sequence numbers are tied to its identity. Re-provision with a fresh agent ID and retire prior records via a controlled migration (retirement UI pending).

### Windows
Build from Windows or use the CI artifact: `go build -o bin/venus-agent.exe ./cmd/agent`. Compile installer/VenusGuard.iss using Inno Setup 6 after the binary exists. Install, edit C:\ProgramData\VenusGuard\agent.local.json, then run configure-service.ps1 from install directory as Administrator; enter the agent token interactively. This registers the service under LocalService, sets ACLs and recovery policy. The installer is a template and has not been compiled or tested. For Windows FFprobe use a trusted separate installation. Uninstall preserves local data deliberately.

### Deployment
Compose binds API/web to localhost intentionally. Use a reverse proxy with HTTPS in front of web, infrastructure authentication/rate limiting, protected secrets, backups and firewall rules before exposing it. HTTPS cloud URL required except loopback. PostgreSQL TLS is off only within the development Compose network. No RLS, mTLS, login/RBAC or production secret vault yet; tenant scoping is server-side token-derived SQL filtering. API and token provisioning are intended for trusted development operators. Do not use this starter as sole security monitoring or a substitute for real CCTV maintenance.

## Repository
- cmd/cloud: API, bootstrap and background jobs.
- cmd/agent: Windows service / console agent.
- cmd/simulator: TCP/HTTP device simulator.
- internal/model, checks, monitor: metadata validation, adapters, bounded scheduling, threshold state.
- internal/edge/001.sql: embedded SQLite migration, durable sequence outbox.
- internal/cloud/001.sql: embedded PostgreSQL migration, tenant filtering, ingest, heartbeat, incidents.
- internal/notify: SMTP STARTTLS + generic HTTPS SMS adapter.
- metadata/profiles.json: monitoring intervals, timeouts, thresholds and capability switches.
- web: React dashboard using real API reads (no fake production data).
- installer: Windows installer and separate service configuration.
- docs: architecture, compatibility, seven-day plan, validation and API contract.
- CLAUDE.md / AGENTS.md: implementation guardrails.

## Test and build
`go mod tidy && go test ./...`, `go vet ./...`, `cd web && npm install && npm run build`. Set VENUS_TEST_DATABASE_URL to an isolated PostgreSQL test DB for tenant and replay test; test creates records. Commit generated go.sum and package-lock.json after first dependency resolution; lockfiles are absent in this starter due to unavailable toolchain/dependency installation. CI runs the build and tests on future pushes, including Windows cross-build; it has not run yet.
