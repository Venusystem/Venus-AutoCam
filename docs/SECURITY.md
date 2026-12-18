# Security

Threat model summary and operational security procedures for Venus Guard.
Controls marked *(backend)*, *(agent)* or *(web)* are implemented by those
workstreams per `docs/API_CONTRACT.md`; this document states the required
behaviour and how deployment supports it. A control is only "verified" when the
corresponding row in `docs/TEST_PLAN.md` has evidence.

Report vulnerabilities to security@atova.example (private). Do not open public
issues for security problems.

## 1. Assets

| Asset | Where | Impact if exposed |
|---|---|---|
| Tenant data (sites, devices, incidents, users, audit) | PostgreSQL | cross-customer disclosure, contractual/legal breach |
| User passwords (hashes) and sessions | PostgreSQL, `vg_session` cookie | account takeover |
| Agent tokens | hash in PostgreSQL; DPAPI-protected on site PC | event injection / impersonation of a site |
| Camera/NVR credentials | DPAPI vault on the site PC only | access to customer CCTV |
| Update signing key (ed25519 private) | CI secret only | malicious agent update to every site |
| Authenticode certificate | CI secret / HSM | signed malware under ATOVA's name |
| SMTP/SMS credentials | cloud env | spam/fraud, cost |
| Backups | backup volume + off-host copy | full data disclosure |

## 2. Trust boundaries and threats

| Boundary | Threats | Controls |
|---|---|---|
| Browser ↔ cloud | credential stuffing, XSS, CSRF, clickjacking, session theft | TLS + HSTS (Caddy); `HttpOnly; Secure; SameSite=Strict` cookie *(backend)*; `X-Venus-CSRF` header on non-GET *(backend)*; CSP `default-src 'self'`, `frame-ancestors 'none'`, nosniff, `Referrer-Policy: no-referrer`, Permissions-Policy (`web/nginx.conf`); login rate limit at nginx (10/min/IP, burst 5) + per-account lockout *(backend)*; forced password change for bootstrap/temporary passwords *(backend)* |
| Tenant ↔ tenant | IDOR, missing `WHERE company_id`, privilege escalation | tenant derived from the session's active company, never from request bodies *(backend)*; PostgreSQL Row-Level Security on every tenant table as defence in depth (§3); permission checks per route; isolation tests for every route (TEST_PLAN TI-*) |
| ATOVA staff ↔ tenant | over-broad support access | platform admins see aggregates only; entering a company requires a customer-issued, time-limited support grant; every admin call audited *(backend)* |
| Agent ↔ cloud | stolen token, replay, flooding, fake updates | outbound HTTPS only; per-agent bearer token (stored as hash in the cloud, DPAPI on the PC); single-use 24 h enrollment codes; token rotation and revoke; per-agent sequence dedupe; 429 rate limiting; signed update manifest (§5) |
| Agent ↔ cameras (site LAN) | credential leakage, weakening camera security | credentials only in the local DPAPI vault, never sent to the cloud, logs or source control; HTTPS/Digest to devices where supported; no change to camera auth settings; **no camera port forwarding or Internet exposure** |
| Site PC (local) | local users reading secrets, tampering | `C:\ProgramData\VenusGuard` ACL: SYSTEM, Administrators, service account only (installer verifies); service runs as a low-privilege account; signed binaries |
| Supply chain | malicious dependency or action | `go mod verify`, `govulncheck`, `npm audit` in CI; actions pinned to commit SHAs; Dependabot; reproducible `-trimpath` builds; release checksums |
| Operations | leaked `.env`, backups, logs | `.env` 0600; DB without published port and on an internal network; encrypted off-host backups; logs exclude secrets |

## 3. Tenant isolation (RLS)

Required design *(backend)*:

- Every tenant-owned table has `company_id` and `ENABLE ROW LEVEL SECURITY`
  with a policy `company_id = current_setting('venus.company_id', true)`
  (or equivalent). Tables are owned by a migration role; the API connects as a
  role that is **not** the owner (or tables use `FORCE ROW LEVEL SECURITY`), so
  policies apply to it.
- Each request sets `venus.company_id` with `SET LOCAL` inside its transaction,
  from the authenticated session only. Platform-admin aggregate queries use a
  separate, audited code path.
- Integration tests (`internal/cloud/platform_test.go`) assert that company A
  cannot read company B markers through every company GET route and every report,
  that every mutation against company B objects fails, and that an unfiltered
  query or cross-tenant insert inside a tenant transaction is blocked by RLS.
  Stale-session-after-membership-removal is handled in code (membership is
  re-checked on every request) but has no dedicated test yet.

Deployment note: tenant request transactions run `SET LOCAL ROLE venus_tenant`
(NOBYPASSRLS), so RLS applies to them even when `DATABASE_URL` connects as the
Compose superuser `venus` (verified by `TestRowLevelSecurityBlocksUnfilteredQueries`).
Platform-scope paths (auth lookups, workers, admin API) intentionally run as the
connecting role. A superuser application connection is still excessive privilege:
production should use a non-superuser owner role for the API and keep the
superuser for migrations only. Tracked as release gate G-SEC-2.

## 4. Secrets

| Secret | Storage | Who can read |
|---|---|---|
| `POSTGRES_PASSWORD`, SMTP/SMS credentials, `PLATFORM_ADMIN_PASSWORD` | `/opt/venusguard/.env` (0600) → container env | host root / docker group |
| `UPDATE_SIGNING_PRIVATE_KEY` | GitHub Actions secret (protected `release` environment recommended) | release workflow only |
| `SIGNING_CERT_PFX_BASE64` / `_PASSWORD` | GitHub Actions secret, or cloud HSM signing | installer job only |
| Agent token | DPAPI (machine scope) + restrictive ACL under `C:\ProgramData\VenusGuard` | SYSTEM, Administrators, service account |
| Camera credentials | DPAPI **machine-scope** vault (`vault.json`) under `C:\ProgramData\VenusGuard`, protected file DACL; the service SID may only read | SYSTEM, Administrators (can decrypt), service account (read). Accepted trade-off: the technician writes as an administrator and the service reads as `NT SERVICE\VenusGuardAgent`, so user scope cannot work; a local administrator can already act as the service. |
| Backup private key (age/gpg) | offline, two custodians | restore operators |

Never put secrets in: source control, Docker images, command lines (visible in
process lists — the installer passes the enrollment code via environment),
logs, URLs, tickets or chat.

## 5. Signed agent updates

- Release CI computes `sha256` of `venus-agent.exe` and signs the exact bytes
  `"<version>\n<sha256-hex>"` with ed25519 (`scripts/signmanifest`), producing
  `{version,url,sha256,signature}` (signature base64).
- The cloud serves it from `GET /v1/agent/update`; it holds only the public key
  (`UPDATE_SIGNING_PUBLIC_KEY`).
- The agent *(agent)* must: verify the signature against its **compiled-in /
  installer-provisioned** public key (not one fetched from the cloud), download
  over HTTPS, verify sha256 before replacing itself, refuse downgrades, keep the
  previous binary for rollback, and log the outcome.
- Windows binaries are additionally Authenticode-signed with an RFC 3161
  timestamp; unsigned CI artifacts are labelled `UNSIGNED` and must not be
  distributed.

Key generation (offline machine):

```bash
go run ./scripts/signmanifest -genkey -private-out update-signing.key
# prints UPDATE_SIGNING_PUBLIC_KEY=...  -> cloud .env and agent build/installer
# store update-signing.key contents as GitHub secret UPDATE_SIGNING_PRIVATE_KEY,
# set repository variable UPDATE_SIGNING_PUBLIC_KEY for the release cross-check,
# then move the key file to offline storage and shred the working copy.
```

## 6. Rate limiting and abuse

- nginx edge limits: credential endpoints (`/v1/auth/login`,
  `/v1/auth/password`, `/v1/agent/enroll`) 10 req/min/IP with small bursts; all
  `/v1/` 20 req/s/IP, burst 100. Exceeding returns 429.
- Backend *(backend)*: per-account login throttling/lockout, per-agent ingest
  limits (429 with backoff), SMS monthly quota per package, enrollment code
  single-use.
- Notification fan-out is bounded by package limits and escalation policy to
  prevent cost attacks via induced device flapping.

## 7. Secret rotation procedures

Rotate immediately on suspected exposure, on staff departure with access, and at
least annually.

| Secret | Procedure | Impact |
|---|---|---|
| Database password | `docker compose exec db psql -U venus -c "ALTER ROLE venus PASSWORD '<new>'"` → update `POSTGRES_PASSWORD` in `.env` → `docker compose up -d` (recreates migrate, cloud, backup) | seconds of API downtime |
| SMTP / SMS credentials | create new credential at provider → update `.env` → `docker compose up -d cloud` → send test notification → revoke old credential | none if overlapped |
| User password / session | user changes password (invalidates other sessions *(backend)*); admins can disable a user | — |
| Super admin bootstrap password | change at first login (forced); remove `PLATFORM_ADMIN_PASSWORD` from `.env` | — |
| Agent token | normal: cloud sets `rotate:true` in heartbeat → agent calls `/v1/agent/rotate`; old token valid until the new one is used. Compromise: revoke the agent in the web app, create a new enrollment code, run `configure-service.ps1 -Mode Install` on the site PC | site offline until re-enrolled (compromise case) |
| Enrollment code | single-use, 24 h; revoke unused codes if leaked | — |
| Camera credentials | change on the device, then update in the agent's local vault | checks UNKNOWN until updated |
| Update signing key | generate new pair → ship a release whose agent trusts **both** old and new public keys, signed with the old key → after all agents run it, switch CI secret to the new key and cloud `UPDATE_SIGNING_PUBLIC_KEY` → next release drops the old key. If the old key is compromised: revoke trust in an emergency installer-based rollout | requires planned release |
| Authenticode certificate | revoke with the CA if compromised; new certificate → update secrets; timestamped old signatures remain valid unless revoked with a date | — |
| Backup encryption key | new age/gpg key pair → update recipient in `.env` → keep old private key until the last backup encrypted with it has expired | — |
| TLS certificates | automatic (Caddy); on key compromise delete `caddy_data` volume certificate and restart proxy, revoke with ACME CA | seconds |
| GitHub tokens / deploy keys | revoke in GitHub settings, re-issue with least privilege | — |

## 8. Hardening checklist (deployment)

- [ ] `COOKIE_SECURE=true`, `PUBLIC_BASE_URL=https://...`
- [ ] proxy profile (or own LB) with HSTS; port 8080/3000 not reachable from outside
- [ ] DB not published; `backend` network internal
- [ ] separate non-superuser DB role for the API (G-SEC-2)
- [ ] `.env` 0600, no secrets in shell history
- [ ] encrypted, off-host, monitored backups; restore drill done
- [ ] OS auto-updates; SSH key-only, restricted source IPs
- [ ] only signed agent installers distributed
- [ ] external penetration test before general availability
