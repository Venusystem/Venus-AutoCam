# Release gates (go / no-go)

A production release (customer sites, paid tenants) requires **every gate MET**
with evidence linked in `docs/TEST_PLAN.md`. A gate is MET only when its
evidence exists for the exact release candidate (or, for hardware gates, for an
agent build with no relevant changes since). Pilot deployments with written
customer consent may proceed with gates marked *pilot-waivable*, listed in the
pilot agreement.

Status values: **NOT MET** (default), **MET** (evidence linked), **WAIVED**
(pilot only; name, date, reason).

Last reviewed: 2026-12-18 — release candidate: none.

| Gate | Requirement | Test IDs | Status | Evidence / notes |
|---|---|---|---|---|
| G-CI | CI green on the release commit: Go race tests with PostgreSQL, vet, gofmt, staticcheck, govulncheck, Windows build/tests, web build, images | U-1…U-6, U-8 | NOT MET | No release commit yet. First full CI run on the work branch (50272873813, 2026-12-18): web, images, Windows tests, scripts, installer passed; **govulncheck failed** (10 reachable vulns in excelize v2.9.0, x/text v0.23.0, pgx v5.7.2), so race tests were skipped. Dependencies upgraded (excelize v2.11.1, x/text v0.45.0, pgx v5.13.0; Go ≥ 1.26); race tests with PostgreSQL and staticcheck pass locally on Go 1.27.5; re-run pending |
| G-INT | Integration suite (auth, agent protocol, incidents, notifications, limits) | I-1…I-6 | NOT MET | |
| G-SEC-1 | Tenant isolation: route matrix and RLS tests pass; platform-admin restrictions | TI-1…TI-5 | NOT MET | |
| G-SEC-2 | API uses a non-superuser, non-owner DB role so RLS applies | TI-2 | NOT MET | Compose currently connects as the `venus` superuser (see `docs/SECURITY.md` §3) |
| G-SEC-3 | External penetration test, no open high/critical | TI-6 | NOT MET | *pilot-waivable* |
| G-SEC-4 | Secrets: no secrets in repo/images/logs; `.env` handling; rotation procedures rehearsed once | HW-4, SECURITY §7 | NOT MET | |
| G-HW | Hardware UAT on each supported model/firmware; compatibility matrix updated | HW-1…HW-4 | NOT MET | no real devices tested |
| G-SCALE | 64-camera benchmark and cloud load test | B-1…B-3 | NOT MET | |
| G-NOTIFY | Real SMS and e-mail delivery, failure handling, escalation | N-1…N-4 | NOT MET | |
| G-OFFLINE | Offline sync / fault injection | OS-1…OS-4 | NOT MET | |
| G-WIN | Windows install, ACL, DPAPI, reboot, upgrade, auto-update, uninstall | W-1…W-7 | NOT MET | Partial, Windows Server 2025 runner only, unsigned build, simulator devices (`windows-agent-e2e.yml`, run 50272873767): W-1 silent install/enrollment ✔ (wizard not run); W-2 ACLs ✔ by `icacls` (no standard-user access attempt); W-3 DPAPI token + vault ✔ (copy-to-other-PC not tried); W-5 upgrade ✔ silent only, identity kept; W-7 default uninstall keeps data, `/PURGEDATA=1` removes it ✔. **Missing:** W-4 reboot, W-6 auto-update on Windows, Windows 10/11 and Server 2019/2022, interactive installs |
| G-SIGN | Authenticode-signed installer, uninstaller and agent; ed25519-signed update manifest; SHA256SUMS published | W-8, U-7 | NOT MET | signing pipeline written; no certificate or update key configured; signmanifest unit tests pass locally |
| G-BACKUP | Backup round-trip automated; restore drill and DR exercise on staging; backup monitoring | BR-1…BR-4 | NOT MET | BR-1 passed locally 2026-12-17 only; BR-2…BR-4 not run |
| G-SOAK | 72 h soak on ≥64 real cameras with fault injection | SOAK-1 | NOT MET | harness only (`scripts/soak`); no soak run |
| G-UI | Role menus, security headers, accessibility | UI-1…UI-3 | NOT MET | |
| G-DOCS | DEPLOYMENT, BACKUP_RESTORE, SECURITY, COMPATIBILITY current for this release; release notes list known limitations | – | NOT MET | docs drafted 2026-12-17; must be re-reviewed against the release candidate |

## Decision

**NO-GO** — 0 of 16 gates MET.

## Procedure

1. Tag `vX.Y.Z-rc.N`; the Release workflow builds a draft release.
2. Run/collect the tests above; link evidence in `TEST_PLAN.md`; update this table.
3. Go/no-go meeting: engineering lead, QA, security owner, operations. Record
   attendees, decision and any pilot waivers here.
4. Tag `vX.Y.Z` on the same commit; publish the draft release only after GO.
5. Deploy per `docs/DEPLOYMENT.md` §6; keep the previous images and the
   pre-upgrade backup until the release has run 7 days without rollback.
