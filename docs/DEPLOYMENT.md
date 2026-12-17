# Cloud deployment

How to run the Venus Guard cloud (API + web) for customers. The reference
deployment is a single Linux VM with Docker Compose (`compose.yaml`). Larger
deployments can run the same images on any container platform with a managed
PostgreSQL 16; the environment variables and ordering below still apply.

> Status: the deployment files are validated syntactically (`docker compose
> config`) and the backup/restore scripts are tested, but the full stack has not
> yet been started end to end on a production-like host. See
> `docs/RELEASE_GATES.md`.

## 1. Architecture

```
Internet ──443──► proxy (Caddy, TLS, HSTS) ──► web (nginx: SPA, security headers,
                                                     edge rate limits, /v1 + /healthz proxy)
                                                       │
                                                       ▼
                                   cloud (venus-cloud :8080) ──► db (PostgreSQL 16)
                                       │                              ▲
                                       └──► SMTP / SMS (egress)       │
                                   migrate (one-shot) ────────────────┤
                                   backup (nightly pg_dump) ──────────┘
Edge agents (Windows) ──outbound HTTPS only──► proxy ──► web ──► cloud /v1/agent/*
```

Networks: `backend` is `internal` (no Internet route) and holds db, migrate,
cloud, backup. `frontend` connects proxy, web, cloud. `egress` gives cloud
(SMTP/SMS) and Caddy (ACME) outbound access. The database never publishes a port.

Cameras and NVRs are **never** exposed to the Internet: agents poll them on the
site LAN and only send health metadata outbound. No inbound firewall rule is
needed at customer sites.

## 2. Host preparation

- Ubuntu 24.04 LTS / Debian 12 VM, 2 vCPU / 4 GB RAM / 40 GB SSD minimum for a
  pilot (size the database volume for `retention_days` × events).
- Docker Engine 27+ with the Compose plugin; unattended security upgrades on.
- Firewall: allow 22 (restricted source IPs), 80, 443 (TCP) and 443/UDP (HTTP/3).
  Nothing else.
- Time sync (chrony/systemd-timesyncd): incidents and agent heartbeats depend on it.
- A non-root deploy user in the `docker` group; repository checked out at
  `/opt/venusguard` (or images pulled from GHCR, see 6).

## 3. DNS and TLS

| Record | Value | Purpose |
|---|---|---|
| `guard.example.com` A/AAAA | VM public IP | main app, agent endpoint |
| `*.guard.example.com` A/AAAA (optional) | VM public IP | per-company subdomains (`acme.guard.example.com`) |
| CAA (recommended) | `0 issue "letsencrypt.org"` | restrict certificate issuance |

`compose --profile proxy` runs Caddy with automatic HTTPS for `VG_DOMAIN`
(HTTP-01 / TLS-ALPN-01; ports 80 and 443 must be reachable). HSTS is set
(`max-age=31536000; includeSubDomains`) — only enable after HTTPS works for every
subdomain you serve.

**Company subdomains.** All subdomains route to the same web/cloud containers
(nginx `server_name _`); the backend decides the tenant from the session, never
from the hostname alone. A wildcard certificate needs the DNS-01 challenge,
i.e. a Caddy build with your DNS provider plugin and a narrowly scoped DNS API
token (see the commented block in `deploy/Caddyfile`). Do not use Caddy
on-demand TLS without an `ask` endpoint that allow-lists known company slugs.

**Own load balancer instead of Caddy.** Skip the `proxy` profile, terminate TLS
on the load balancer and forward to `127.0.0.1:${WEB_PORT}` (or bind web to a
private interface). The load balancer must set `X-Forwarded-For` (overwriting
client values) and `X-Forwarded-Proto: https`, and add HSTS. nginx trusts
`X-Forwarded-For` only from private/loopback ranges (`web/nginx.conf`).

## 4. Secrets and configuration

All configuration is environment variables in `/opt/venusguard/.env`
(`chmod 600`, owned by the deploy user, never committed). Start from
`.env.example`.

| Variable | Required | Notes |
|---|---|---|
| `POSTGRES_PASSWORD` | yes | `openssl rand -hex 32` (must be URL-safe: it is embedded in `DATABASE_URL`) |
| `PUBLIC_BASE_URL` | yes | `https://guard.example.com` |
| `COOKIE_SECURE` | yes | `true` in production — the session cookie is then sent only over HTTPS |
| `UPDATE_SIGNING_PUBLIC_KEY` | yes for auto-update | base64 ed25519 public key; private key lives only in CI (`UPDATE_SIGNING_PRIVATE_KEY`) |
| `PLATFORM_ADMIN_EMAIL` / `PLATFORM_ADMIN_PASSWORD` | first run only | consumed by `-bootstrap-admin`; delete the password afterwards |
| `SMTP_ADDRESS`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | for e-mail | STARTTLS submission (587) |
| `SMS_URL`, `SMS_TOKEN`, `SMS_COST_MICROS` | for SMS | HTTPS gateway |
| `VG_DOMAIN`, `ACME_EMAIL` | proxy profile | |
| `BACKUP_*` | backup profile | see `docs/BACKUP_RESTORE.md` |
| `VG_REGISTRY`, `VG_VERSION` | releases | e.g. `ghcr.io/<owner>`, `1.2.3` |

Containers receive secrets as environment variables. Restrict who can run
`docker inspect` on the host (it shows them); for stricter environments move
to Docker secrets / a vault with an entrypoint wrapper — tracked in
`docs/SECURITY.md`.

Rotation procedures are in `docs/SECURITY.md` §7.

## 5. First deployment

```bash
cd /opt/venusguard
cp .env.example .env && chmod 600 .env && $EDITOR .env      # fill secrets, COOKIE_SECURE=true
docker compose build                                         # or pull released images (§6)
docker compose up -d db
docker compose run --rm migrate                              # schema migrations (idempotent)
docker compose --profile setup run --rm bootstrap-admin      # creates the ATOVA super admin once
sed -i 's/^PLATFORM_ADMIN_PASSWORD=.*/PLATFORM_ADMIN_PASSWORD=/' .env
docker compose --profile proxy --profile backup up -d        # db, migrate, cloud, web, proxy, backup
docker compose ps
curl -fsS https://guard.example.com/healthz
```

Then, as the super admin: sign in, change the password (forced at first
login), create packages, create the first company and its admin, and verify
that the company admin cannot see platform pages.

Agent onboarding: company admin → Agents → Add agent → copy the one-time code →
run the signed Windows installer on the site PC (see `installer/README.md`).

## 6. Upgrades

Release artifacts come from the `Release` workflow: images on GHCR
(`venus-guard-cloud|web|backup:<version>`, digests in the release),
`SHA256SUMS`, the Windows installer and a signed `update-manifest.json`.

1. Read the release notes; confirm `docs/RELEASE_GATES.md` is green for it.
2. Take a manual backup and verify it lists: `docker compose --profile backup run --rm --entrypoint backup.sh backup`.
3. Set `VG_REGISTRY` and `VG_VERSION` in `.env`, then:
   ```bash
   docker compose pull
   docker compose up -d migrate          # runs -migrate-only; cloud waits for it
   docker compose up -d                  # recreates cloud and web
   docker compose --profile proxy --profile backup up -d
   curl -fsS https://guard.example.com/healthz
   ```
4. Watch logs for 15 minutes (`docker compose logs -f cloud`), check the admin
   overview (agents reachable, notification queue) and one dashboard per tier.

Migrations must be forward-only and backward-compatible with the previous
cloud version for one release (expand → migrate → contract), so a rollback is
"redeploy the previous image". If a migration is not backward compatible, the
release notes say so and rollback means restoring the pre-upgrade backup
(`docs/BACKUP_RESTORE.md`).

Agents upgrade themselves from the signed manifest (`GET /v1/agent/update`) or
via the installer (`VenusGuardSetup-<v>.exe /VERYSILENT`), which preserves data.

## 7. Monitoring

| What | How | Alert when |
|---|---|---|
| API liveness | external HTTPS check of `/healthz` every 1 min (any uptime service) | 2 consecutive failures |
| TLS certificate | expiry check | < 14 days |
| Containers | `docker compose ps`; `restart: unless-stopped` | any service restarting repeatedly |
| Agents | admin overview `agents_reachable / agents_total` | unexpected drop |
| Notification queue | admin overview `notification_queue` | growing for > 15 min |
| SMS / e-mail spend | `/v1/admin/usage` | above budget |
| Database size | admin overview `db_bytes`, host disk | > 70 % disk |
| Backups | `backups/latest.json` `created_at` | older than 26 h, or backup container logs `FAILED` |
| Host | CPU, RAM, disk, Docker daemon | standard thresholds |

Logs: JSON-file driver with rotation (20 MB × 5 per container). Ship them to a
central log store if available; never log request bodies of `/v1/auth/*` or
agent tokens.

## 8. Operational commands

```bash
docker compose exec db psql -U venus venusguard          # DB shell (no published port)
docker compose logs --since 1h cloud
docker compose --profile setup run --rm bootstrap-admin  # only on a fresh database
docker compose down                                      # keeps volumes; NEVER add -v in production
```
