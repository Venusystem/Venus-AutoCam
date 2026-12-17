# 72-hour soak test harness

**Status: harness only. No soak has been run.** `soak.py --self-test` proves the
sampler works against a fake cloud; it says nothing about Venus Guard stability.
Gate "72 h soak" in `docs/RELEASE_GATES.md` stays NOT MET until a real run with
the evidence below is attached.

## Goal

Show that one edge agent monitoring a real site with **64+ cameras and their
NVR(s)**, plus the cloud it reports to, run for 72 hours without:

- memory/handle leaks (agent RSS and handle count flat after warm-up),
- check-schedule drift (probe lag bounded),
- event backlog (outbox queue drains; nothing lost across induced outages),
- cloud unavailability or alert storms,
- crashes or service restarts.

## Setup

| Item | Requirement |
|---|---|
| Site | ≥64 real IP cameras + ≥1 NVR (Hikvision models from `docs/COMPATIBILITY.md`), authorized read-only credentials |
| Agent host | the Windows PC model intended for customers; record CPU, RAM, disk, OS build |
| Agent build | signed release candidate installed with the real installer |
| Cloud | production-like deployment (`compose.yaml` + `proxy` profile) with backups on |
| Accounts | a dedicated read-only dashboard user for the sampler (`/v1/agents`) |
| Notifications | real SMTP + SMS provider with test recipients |
| Clock | NTP on agent host and cloud |

## Running the sampler

On the agent host (Python 3.9+, no third-party packages):

```powershell
$env:VG_SOAK_PASSWORD = Read-Host "soak viewer password"   # not stored anywhere
python scripts\soak\soak.py `
  --cloud-url https://guard.example.com `
  --agent-exe "C:\Program Files\VenusGuard\venus-agent.exe" `
  --agent-config C:\ProgramData\VenusGuard\agent.local.json `
  --login-email soak-viewer@example.com --agent-id <agent id from the web app> `
  --interval 30s --duration 72h --out C:\soak\site1.csv
```

Run it in a separate session that survives logoff (e.g. a scheduled task "run
whether user is logged on or not") so an RDP disconnect does not stop it. The CSV
is appended to, so a restarted sampler continues the same file (`elapsed_s`
restarts; use `timestamp_utc`).

Optionally run a second sampler from an external network with only
`--cloud-url` to measure cloud availability from the outside.

### CSV columns

| Column | Source |
|---|---|
| `healthz_ok`, `healthz_status`, `healthz_latency_ms` | `GET /healthz` |
| `agent_status_ok`, `agent_version`, `agent_uptime_s`, `agent_queue_depth`, `agent_max_check_lag_s`, `agent_devices`, `agent_heap_bytes` | `venus-agent status` (JSON or `key: value` lines) |
| `proc_pid`, `proc_cpu_pct` (of all cores), `proc_rss_bytes`, `proc_threads`, `proc_handles` | `Get-Process` (Windows) or `/proc` (Linux) |
| `host_cpu_pct`, `host_mem_used_pct` | `Win32_Processor`/`Win32_OperatingSystem` or `/proc` |
| `cloud_agent_reachable`, `cloud_agent_last_seen_age_s`, `cloud_agent_queue_depth` | `GET /v1/agents` (cloud's view, i.e. heartbeat path) |
| `errors` | probe failures in that sample |

A change of `proc_pid` or a drop in `agent_uptime_s` means the service restarted:
investigate every occurrence.

## Fault injection schedule (during the 72 h)

Record exact UTC times in the run log; the CSV shows the effect.

| Hour | Action | Expected |
|---|---|---|
| 6 | unplug one camera for 15 min | one incident, one notification per policy, recovery + downtime recorded |
| 12 | power off the NVR for 15 min | NVR incident; child camera alerts suppressed/deferred, no storm |
| 24 | block agent internet for 2 h (firewall rule) | `agent_queue_depth` rises, monitoring continues locally; after restore queue drains to 0, no duplicate incidents, heartbeat-loss alert raised and cleared |
| 36 | restart the cloud stack (`docker compose restart cloud`) | agent retries with backoff; no data loss |
| 48 | reboot the agent PC | service starts automatically; same agent ID; sequence continues |
| 60 | run a backup + restore drill on a copy (`docs/BACKUP_RESTORE.md`) | no impact on ingestion |

## Pass criteria (defaults in `soak.py`, adjustable by flags)

| Criterion | Default | Flag |
|---|---|---|
| Duration | ≥ 72 h of samples | `--min-hours` |
| Cloud `/healthz` availability | ≥ 99.9 % of samples | `--min-availability` |
| Max check lag | ≤ 120 s (excluding the injected internet outage) | `--max-lag` |
| Agent RSS and handle growth, hour 2 → last hour | ≤ 10 % | `--max-growth` |
| Agent average CPU | ≤ 10 % of all cores | `--max-cpu-avg` |
| Queue at end | 0 | – |
| Unplanned agent restarts | 0 | manual (pid/uptime) |
| Every injected fault produced the expected incident/notification and recovery | 100 % | manual (web app + notification log) |
| No duplicate or lost events across outages | 0 | manual (compare agent `seq` vs cloud inbox) |

`<out>.summary.json` holds the computed values and a per-criterion verdict;
`overall` is `PASS` only when every automated criterion passes. Manual criteria
are recorded in `docs/TEST_PLAN.md` (row SOAK-1).

## Evidence to attach

- `site1.csv`, `site1.csv.summary.json`
- run log with fault-injection times and observations
- agent host spec, agent version, cloud version, camera/NVR model + firmware list
- screenshots/exports of incidents and notifications for each fault
- Windows Event Log (Application/System) export for the agent host
