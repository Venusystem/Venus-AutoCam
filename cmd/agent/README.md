# venus-agent

On-site monitoring agent. Runs checks from metadata profiles, keeps state and
an ordered outbox in SQLite, and talks to the cloud over the agent protocol in
`docs/API_CONTRACT.md` ("Agent protocol").

## Commands

| Command | Purpose |
|---|---|
| `venus-agent [run] -config FILE [-token-file FILE]` | Run the agent (foreground, or under the Windows SCM). No subcommand = `run`, so the v0.1 service command line still works. |
| `venus-agent enroll -config FILE -code CODE [-force] [-hostname NAME]` | `POST /v1/agent/enroll`; stores `agent_id` in SQLite and the token in the protected token store. The code can also come from `VENUS_ENROLL_CODE`. Refuses to replace an identity without `-force`. |
| `venus-agent status -config FILE` | Local queue depth, oldest queued event, last heartbeat/delivery result, token presence (never the value) and per-device check state. |
| `venus-agent install-service -config FILE [-no-acl]` | Windows, elevated. Registers `VenusGuardAgent`. |
| `venus-agent uninstall-service` | Windows, elevated. Stops and deletes the service; keeps config, database and tokens. |
| `venus-agent apply-update -config FILE` | Re-verifies a staged signed update and swaps binaries (run with the service stopped). |
| `venus-agent version` | Print the build version. |

Without `-config`, every command uses `%ProgramData%\VenusGuard\agent.local.json`
on Windows (so the installer can run `install-service` with no flags) and
`agent.local.json` in the working directory elsewhere. A config with an empty
`devices` list is valid: the agent starts and heartbeats with zero devices.

The default build version is `dev`; release builds must pass a semantic
version, otherwise update checks fail the version comparison and no update is
ever staged.

Build with a version and (optionally) the update public key:

```
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
  -ldflags "-X main.version=1.2.3 -X github.com/Venusystem/venus-guard/internal/update.BuildPublicKey=<base64 ed25519 pub>" \
  -o bin/venus-agent.exe ./cmd/agent
```

## Configuration fields added in v0.2

All optional; relative paths resolve against the config file's directory.

| Field | Default | Meaning |
|---|---|---|
| `lanes.tcp` / `lanes.api` / `lanes.video` | 32 / 8 / 4 | Worker pool sizes. `tcp` checks use the tcp lane; `rtsp` and `frozen-video` the video lane; everything else the api lane. |
| `outbox_max_rows` | 200000 | Outbox cap. Above it, the oldest UNKNOWN/PASS events superseded by a newer event for the same device/check are deleted. FAIL/NOT_SUPPORTED events and the latest event per device/check are never deleted, so the cap is soft. |
| `parent_check_id` | `connectivity` | NVR check whose FAIL state makes cameras' via-NVR checks report UNKNOWN "parent NVR unavailable". |
| `token_path` | `<database dir>/agent-token.dpapi` (Windows) or `agent-token` | Token store. `.pending` and `.import` siblings are used for rotation and enrollment hand-off. |
| `vault_path` | `<database dir>/vault.json` | Local device credential vault (internal/vault). |
| `device_tls` | – | `{device_id: {ca_file, pin_sha256}}` HTTPS trust per device for Hikvision ISAPI. |
| `ffmpeg` | – | ffmpeg binary for frozen-video checks. |
| `update_public_key` | – | Base64 ed25519 key, used only if none was compiled in. |
| `update_check_minutes` | 360 | Update poll interval; negative disables. Updates are also disabled when no key is available. |
| `log_file` / `log_max_bytes` | – / 10 MiB | Rotating log (5 backups). Under the SCM the default is `<database dir>/logs/agent.log`. |

Check types `hikvision-channel-status`, `recording-search` and `video-loss` are
treated as answered via the parent NVR (as are checks with `"via_parent": true`).

## Token storage

* Windows: DPAPI (`CryptProtectData`). The service token is current-user scope
  for the service's virtual account, so only that account can decrypt it.
  `enroll` normally runs as an administrator, so it writes a machine-scope
  hand-off blob (`<token_path>.import`, protected by the data directory ACL).
  On its first start the service decrypts it, re-protects it with its own user
  scope and deletes the hand-off file.
* Other platforms (development/tests): a `0600` file.

## Camera credential vault

`vault.json` (internal/vault) is written by a technician (`discover vault -set`,
as an administrator) and read by the service, so on Windows it uses DPAPI
**machine scope** (`dpapi-machine`) with ref-bound entropy, and every write sets
a protected DACL: SYSTEM, Administrators and the writer full control, the
service SID (`NT SERVICE\VenusGuardAgent`) read. Trade-off: any local
administrator can decrypt it; a copy is useless on another machine. A vault
written by an older build (scheme `dpapi`) is refused with a message to re-enter
the credentials. Checks whose credential is missing or undecryptable report
UNKNOWN with a detail naming the ref and the fix (never the secret).

## Logging

`<database dir>/logs/agent.log` (rotated). Under the SCM there is no usable
console, so log lines go to the file first and to the console only
best-effort.
* Fallbacks for development: `-token-file` or `VENUS_AGENT_TOKEN`, used only when
  no enrolled token is stored. Rotated tokens cannot be persisted for fallbacks,
  so rotation is skipped (logged).
* Rotation: when a heartbeat returns `rotate: true` the agent calls
  `POST /v1/agent/rotate`, writes the new token to `<token_path>.pending` and uses
  it. The first 2xx promotes it to the main store; a 401 with the pending token
  reverts to the old one. The old token is kept until the new one succeeds.
* Tokens are never logged or printed.

## Cloud failure handling

Heartbeat (30 s) and event delivery (5 s, batches of 100, delete-after-ack) are
separate goroutines; a stalled delivery does not delay heartbeats.
401 (logged once as "agent token rejected/revoked"), 403 `suspended`, 429, 5xx
and network errors all back off exponentially with jitter (cap 5 minutes;
`Retry-After` respected). Local monitoring and buffering never stop.

## Windows service

`install-service` creates `VenusGuardAgent` with automatic (delayed) start,
running as the virtual account `NT SERVICE\VenusGuardAgent` (no password,
created by the SCM, has its own profile so user-scope DPAPI works). Recovery:
restart after 10 s, 30 s, 60 s; failure count reset after 1 day; also applied
to non-crash failures (non-zero exit). Unless `-no-acl` is given, the config
directory gets a protected DACL: SYSTEM and Administrators full control, the
service SID modify.

## Signed updates

`GET /v1/agent/update` → `{version, url, sha256, signature}` or 204. The agent
verifies the ed25519 signature (std base64) over exactly
`version + "\n" + sha256hex` (lowercase hex; version as sent, without a leading
"v") with a public key given as std base64 of the 32 raw bytes, refuses
downgrades and same versions (semver), downloads over HTTPS only (200 MiB cap),
verifies sha256 and stages `venus-agent.exe.new` plus the signed manifest
`venus-agent.exe.new.json` next to the binary. It then exits with **code 75**
(service-specific exit code under the SCM). It never executes the download.

Applying: run `venus-agent apply-update -config ...` (from the installer-provided
updater or an administrator) with the service stopped; it re-verifies the
signature, version and hash and renames `venus-agent.exe` → `.exe.old`,
`.exe.new` → `.exe`. Then start the service. If nothing applies the update,
the SCM recovery action restarts the old binary, which sees the update already
staged and does not exit again.

## Not verified

Verified on Windows Server 2025 (GitHub-hosted runner, `.github/workflows/
windows-agent-e2e.yml`): service install under the virtual account, delayed
auto-start, SCM recovery after a killed process, data-directory and vault ACLs,
DPAPI token hand-off, vault read by the service, heartbeats, incident
confirm/resolve, uninstall. **Not verified:** Windows 10/11 desktop editions,
reboot survival, the auto-update binary swap on Windows, a signed binary, and
any real camera/NVR (the run uses the simulator).
