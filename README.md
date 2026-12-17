# Venus Guard — CCTV & Infrastructure Monitoring
**ATOVA Technologies Ltd · v0.2 development build · December 2026**

Multi-tenant SaaS for monitoring CCTV infrastructure. Each customer site runs one Go
agent. The agent checks Hikvision NVRs/cameras (ISAPI, ONVIF, RTSP/FFprobe), keeps
state and an ordered outbox in SQLite, and talks **outbound only** to a Go +
PostgreSQL cloud API. The cloud raises incidents, sends SMS/e-mail alerts and serves
a React dashboard. Footage and camera credentials stay on site.

**Status: not production-ready.** All 16 gates in
[docs/RELEASE_GATES.md](docs/RELEASE_GATES.md) are unmet. No real Hikvision model or
firmware has been tested, and the agent has not run on real Windows. Read
[COMPATIBILITY](docs/COMPATIBILITY.md) before installing anything at a customer site.

## What exists
- **Cloud** (`cmd/cloud`, `internal/cloud`): PostgreSQL with row-level security per
  company. Includes:
  - Argon2id login sessions with CSRF protection, RBAC and lockout.
  - A platform (ATOVA) admin portal. Its access to customer data is granted by the
    customer for a fixed time and audited.
  - Agent enrollment codes, token rotation and revocation, and signed agent updates.
  - The incident lifecycle (suspected → confirmed → acknowledged → assigned →
    maintenance → recovering → resolved), with NVR and site suppression.
  - Escalation, notification queueing with retries, quotas and usage tracking.
  - Subscription limits, nine reports (CSV/XLSX/PDF) and an append-only audit log.
- **Agent** (`cmd/agent`, `internal/edge`, `internal/monitor`):
  - Bounded worker lanes and an offline outbox with compaction.
  - DPAPI credential and token storage on Windows.
  - Runs as a Windows service. See [cmd/agent/README.md](cmd/agent/README.md).
- **Checks** (`internal/checks`): TCP, Hikvision ISAPI with Digest auth (device info,
  channel status, HDD, recording search), ONVIF, RTSP via ffprobe, and frozen video
  via ffmpeg. Unsupported, authentication and configuration problems report
  `NOT_SUPPORTED` or `UNKNOWN`, never a fault and never healthy.
- **Web** (`web`): React + TypeScript + Vite + Tailwind, shadcn-style components,
  tabs and dialogs.
- **Delivery**:
  - Docker Compose, with profiles for a TLS proxy and encrypted backups.
  - An Inno Setup template and GitHub Actions CI/release workflows.
  - Docs in [DEPLOYMENT](docs/DEPLOYMENT.md), [SECURITY](docs/SECURITY.md) and
    [BACKUP_RESTORE](docs/BACKUP_RESTORE.md).

## Quick start (development, Linux/macOS/WSL)
Prerequisites: Go 1.24+, Node 22, Docker Compose, and optionally ffprobe/ffmpeg.

1. Copy `.env.example` to `.env` (`chmod 600 .env`). Set `POSTGRES_PASSWORD`
   (`openssl rand -hex 32`), `PLATFORM_ADMIN_EMAIL` and `PLATFORM_ADMIN_PASSWORD`.
2. Start the stack and create the platform admin. After this, remove the password
   from `.env`; it must be changed at first login.
   ```bash
   docker compose up --build -d db migrate cloud web
   ```
   ```bash
   docker compose --profile setup run --rm bootstrap-admin
   ```
3. Open http://127.0.0.1:3000 and sign in as the platform admin. Under
   **Companies → Create company**, create a customer. Its admin gets a one-time
   temporary password.
4. Sign in as that company admin and change the password. Under **Sites**, create a
   site, then choose **Enroll agent** to get a single-use code.
5. Run the simulator, store its ISAPI credential in the local vault, then enroll and
   run the agent:
   ```bash
   VENUS_SIM_PASSWORD=$(openssl rand -hex 12) go run ./cmd/simulator
   ```
   In a second terminal, store the same password under the reference `sim-nvr`
   (it is read from stdin):
   ```bash
   go run ./cmd/discover vault -vault vault.json -set sim-nvr -user admin
   ```
   Then copy `agent.example.json` to `agent.local.json`. Point its devices at the
   `simulator-hikvision` / `simulator-hikvision-camera` profiles with
   `"credential_ref": "sim-nvr"`, and run:
   ```bash
   go run ./cmd/agent enroll -config agent.local.json -code <CODE>
   ```
   ```bash
   go run ./cmd/agent -config agent.local.json
   ```
6. Inject faults, for example
   `curl -X POST 'http://127.0.0.1:8082/control?channel=2&recording=off'`
   (see `cmd/simulator`). You can also stop the simulator (NVR outage) or the agent
   (site unreachable), and watch incidents open, confirm, recover and resolve.

The simulator proves the pipeline works, **not** hardware compatibility. All logical
devices share one process and there is no video stream.

### Real devices
Use the `hikvision-nvr` / `hikvision-camera` profiles. Their ISAPI recording, HDD and
channel checks are **disabled** until a model/firmware passes UAT
(`scripts/validate_starter.py` enforces this). Store credentials with
`discover vault`. Never put credentials in `agent.local.json`, and never weaken
camera authentication. Tested manufacturer models: **none**.

### Windows agent
Cross-build with:
```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o bin/venus-agent.exe ./cmd/agent
```
The service commands are `venus-agent enroll`, then `venus-agent install-service`
(elevated). See [cmd/agent/README.md](cmd/agent/README.md) and
[installer/README.md](installer/README.md).

Known gap: `installer/configure-service.ps1` still follows the v0.1 token-file and
`sc.exe` flow, and has not been aligned with `enroll` / `install-service`. Neither
the installer nor the service has been run on Windows.

## Test and build
```bash
gofmt -l . && go vet ./... && go test -race ./...
```
```bash
VENUS_TEST_DATABASE_URL=postgres://...isolated_test_db go test -race ./internal/cloud
```
The second command runs the tenant isolation, RLS, lifecycle and subscription tests.
It writes to the database, so never point it at real data.
```bash
cd web && npm ci && npm run lint && npx vitest run && npm run build
```
```bash
python3 scripts/validate_starter.py
```

## Repository
| Path | Contents |
|---|---|
| `cmd/cloud`, `internal/cloud` | API, workers, migrations (`internal/cloud/migrations`) |
| `cmd/agent`, `internal/edge`, `internal/monitor`, `internal/update`, `internal/service` | Site agent |
| `internal/checks`, `cmd/discover`, `cmd/simulator` | Device adapters, discovery/vault CLI, Hikvision simulator |
| `internal/meta`, `metadata/profiles.json` | Validated, versioned metadata (permissions, policies, packages, check profiles) |
| `internal/notify`, `internal/vault` | SMTP/SMS senders; local credential vault |
| `web` | Dashboard and admin portal |
| `installer`, `deploy`, `compose.yaml`, `.github` | Packaging, deployment, CI/CD |
| `docs` | Architecture, API contract, compatibility, security, test plan, release gates |
