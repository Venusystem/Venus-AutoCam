# Test plan

Each row has an ID, how to run it, the pass criteria, and an **Evidence** column
(link to CI run, log file, report, photo, ticket) that stays blank until the
test has actually been executed and passed. "Executed in development" notes
are not evidence for hardware/customer gates. Release gates
(`docs/RELEASE_GATES.md`) reference these IDs.

Environments: **CI** = GitHub Actions; **STG** = staging cloud deployed with
`compose.yaml` + proxy profile; **LAB** = ATOVA lab with real Hikvision devices;
**PILOT** = first customer site.

## 1. Automated (every commit)

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| U-1 | Go unit tests, race detector | CI `go` job: `go test -race ./...` | 0 failures, 0 races | |
| U-2 | Static analysis | CI: gofmt, `go vet`, staticcheck, `go mod verify`, tidy check | no findings | |
| U-3 | Vulnerabilities | CI: govulncheck, `npm audit --omit=dev --audit-level=high` | no reachable vulns / no high+ prod advisories | |
| U-4 | Windows build + tests | CI `windows` job | tests pass on windows-latest; `venus-agent.exe` built | |
| U-5 | Web | CI `web` job: `npm ci`, lint (if present), tests (if present), build | build succeeds, 0 lint errors | |
| U-6 | Images | CI `docker` job: cloud/web/backup images, `docker compose config` | all build; compose valid for all profiles | |
| U-7 | Update manifest signer | `go test ./scripts/signmanifest` | sign/verify round trip; tampered version/hash/binary rejected | |
| U-8 | Coverage | CI artifact `go-coverage` | recorded; cloud auth/tenancy packages ≥ 70 % statements | |

## 2. Integration (CI with PostgreSQL service, `VENUS_TEST_DATABASE_URL`)

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| I-1 | Migrations | fresh DB → `-migrate-only` twice | idempotent, no errors; schema matches | |
| I-2 | Auth & session | login/logout/me/switch/password tests | cookie flags `HttpOnly; Secure; SameSite=Strict`; non-GET without `X-Venus-CSRF` → 403; wrong password throttled | |
| I-3 | Agent protocol | enroll → heartbeat → events → rotate → revoke | single-use code; 401 after revoke; 403 `suspended` handled; duplicate seq ignored; ≤100 events per batch | |
| I-4 | Incident lifecycle | simulated FAIL/PASS/UNKNOWN sequences | states per contract; UNKNOWN never resolves; parent suppression; downtime computed | |
| I-5 | Notifications | fake SMTP/SMS servers | retries, dedupe, escalation levels, quiet when resolved before send | |
| I-6 | Subscription limits | create beyond package limits | `limit_exceeded`; grace/suspended behaviour | |

## 3. Tenant isolation

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| TI-1 | Route matrix | automated test: two companies, every company-scoped route in `API_CONTRACT.md`, user of A requests B's IDs | 404/403 for every cross-tenant read/write; no B data in any response | |
| TI-2 | RLS defence in depth | query each tenant table as the app role with `venus.company_id` = A | only A rows; app role is not table owner / FORCE RLS on | |
| TI-3 | Platform admin | admin without support grant | aggregates only; `/v1/admin/companies/{id}/access` refused without active grant; all calls audited | |
| TI-4 | Membership change | remove user from company while session active | next request loses access | |
| TI-5 | Agent scope | agent token of company A posts events with B device IDs | stored under A only; never visible to B | |
| TI-6 | External pentest | third party | no high/critical open findings | |

## 4. Hardware UAT (LAB)

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| HW-1 | Device inventory | list each Hikvision camera/NVR model + firmware used | recorded in `docs/COMPATIBILITY.md` | |
| HW-2 | Per-check correctness | for each enabled check & model: healthy, unplugged, wrong credentials, disk fault/removed, recording stopped | PASS/FAIL/UNKNOWN/NOT_SUPPORTED exactly as expected; no healthy claim from TCP alone | |
| HW-3 | NVR channel correlation | disconnect NVR uplink | NVR incident; child alerts suppressed/deferred; no storm | |
| HW-4 | Credentials | inspect cloud DB, logs, network capture | no camera credentials or stream URLs leave the site | |

## 5. 64-camera benchmark (LAB)

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| B-1 | Scale | one agent, ≥64 real cameras + NVR, production profiles, 4 h | max check lag ≤ 2× configured interval; agent CPU avg ≤ 10 %, RAM ≤ 300 MB; no timeouts caused by worker saturation | |
| B-2 | Network load | measure agent NIC during B-1 | documented; no continuous video pulled | |
| B-3 | Cloud load | 20 simulated agents × 64 devices against STG | p95 ingest < 500 ms; no 5xx; DB CPU < 70 % | |

## 6. Notifications (STG/LAB, real providers)

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| N-1 | E-mail | real SMTP provider, test recipients | delivered within 2 min; SPF/DKIM pass; correct tenant branding | |
| N-2 | SMS | chosen SMS gateway, test numbers | delivered within 2 min; delivery receipt recorded; cost recorded | |
| N-3 | Failure handling | provider down / invalid number | retries with backoff, final failure visible, no duplicate storm | |
| N-4 | Escalation & quiet hours | per policy | escalates at configured levels only | |

## 7. Offline sync / fault injection (LAB)

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| OS-1 | Internet loss | block agent outbound 2 h with devices failing/recovering meanwhile | local monitoring continues; queue drains after restore; events in order; no loss/duplicates; heartbeat-loss alert raised and cleared | |
| OS-2 | Cloud restart | restart cloud during ingest | agent retries; no loss | |
| OS-3 | Agent crash | kill process mid-batch | service restarts; outbox intact; seq continues | |
| OS-4 | Suspended company | suspend tenant | agent receives 403, keeps buffering; resumes after reactivation | |

## 8. Windows install / upgrade / reboot

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| W-1 | Fresh install | signed installer on clean Win 10/11 and Server 2019/2022 VMs | enrollment via wizard and silent params; service running; agent active in web app |  PARTIAL 2026-12-18: unsigned installer, silent params, Windows Server 2025 runner; service running, agent active (run 50272873767). Wizard, Win 10/11, Server 2019/2022 not run |
| W-2 | ACLs | `icacls C:\ProgramData\VenusGuard`, attempt read as standard user | only SYSTEM, Administrators, service account; standard user denied |  PARTIAL: `icacls` shows only SYSTEM, Administrators, service (data dir) and SYSTEM, Administrators, writer, service read (vault.json); no standard-user read attempt |
| W-3 | DPAPI | inspect token/vault files | not plaintext; unusable when copied to another machine |  PARTIAL: token hand-off and vault decrypted by the service; not plaintext by construction; copy to another machine not tried |
| W-4 | Reboot | reboot 3× | service auto-starts, reconnects within 2 min | |
| W-5 | Upgrade | install N then N+1 (interactive and silent) | no prompts; same agent ID; data/config preserved; outbox delivered |  PARTIAL: silent N→N (same build) over a running install, same agent ID, devices healthy after; interactive and true N→N+1 not run |
| W-6 | Auto-update | serve signed manifest; then a tampered one | signed update applied; tampered/unsigned/downgrade rejected | |
| W-7 | Uninstall | default, then with "delete all data", and `/PURGEDATA` | data kept by default; removed only when chosen; service removed |  PARTIAL: silent default uninstall keeps data and silent repair reuses identity; `/PURGEDATA=1` leaves the data folder empty; interactive "delete all data" not run |
| W-8 | Signatures | `signtool verify /pa` setup, uninstaller, agent | valid, timestamped, ATOVA publisher | |

## 9. Backup / restore

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| BR-1 | Scripted round trip | `make backup-test` (CI `scripts` job). Note: passed once in the authoring environment 2026-12-17 (PostgreSQL 16.15); that is not release evidence — link the CI run for the release commit | plain/age/gpg restores match row counts, content checksum, sequences, RLS policies; tamper & retention checks pass | |
| BR-2 | Restore drill on STG | §4.1 of `BACKUP_RESTORE.md` with a real nightly backup | restore succeeds; counts plausible; app works against restored DB | |
| BR-3 | Disaster recovery | §4.2 on staging VM, timed | RTO ≤ 2 h, RPO ≤ 24 h; agents replay outboxes | |
| BR-4 | Backup monitoring | stop backup service 26 h | alert fires | |

## 10. 72-hour soak

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| SOAK-1 | 72 h soak with fault injection | `scripts/soak/README.md` on LAB/PILOT site with ≥64 cameras | `soak.py` summary `overall: PASS`; zero unplanned restarts; every injected fault handled as expected; no lost/duplicate events | |

## 11. Web UI

| ID | Test | How | Pass criteria | Evidence |
|---|---|---|---|---|
| UI-1 | Role-based menus | log in as each system role | only permitted menus/actions shown; API enforces regardless | |
| UI-2 | Security headers | `curl -I https://STG/` | CSP, frame-ancestors, nosniff, Referrer-Policy, Permissions-Policy, HSTS present; no CSP violations in console | |
| UI-3 | Accessibility & responsive | keyboard-only, screen reader spot check, 360 px width | no blocking issues | |
