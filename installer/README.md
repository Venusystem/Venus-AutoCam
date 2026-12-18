# Venus Guard Windows installer

Status: **template, not yet compiled or tested on Windows.** It was written in a
Linux environment without Inno Setup. CI (`.github/workflows/ci.yml`, job
`installer`) is the first place it is compiled. Installation, upgrade, uninstall,
reboot and ACLs must be verified on a clean Windows 10/11 and Windows Server
2019/2022 host before the "Windows install + reboot" gate in
`docs/RELEASE_GATES.md` can be marked MET.

| File | Purpose |
|---|---|
| `VenusGuard.iss` | Inno Setup 6.4+ script: files, enrollment wizard page, upgrade and uninstall logic |
| `configure-service.ps1` | ACLs, `agent.local.json`, `venus-agent enroll`, `venus-agent install-service`, recovery policy, start. Used by the installer and for manual repair |

## What the installer does

| | Fresh install | Upgrade (service `VenusGuardAgent` exists) | Uninstall |
|---|---|---|---|
| Program files | `C:\Program Files\VenusGuard\` | replaced | removed |
| Data `C:\ProgramData\VenusGuard\` | created, ACL restricted | untouched (ACL re-applied) | **kept** unless "Also delete all local data" is ticked or `/PURGEDATA` is given |
| Questions | cloud URL + enrollment code | none | keep/delete data |
| Service | `enroll`, `install-service`, start | stop → replace binaries → start | `uninstall-service` (fallback `sc delete`) |

Data directory ACL (set before any secret is written, re-applied after the
service is registered): `SYSTEM` and `Administrators` Full control, the service
account Modify, inheritance removed, no `Users`/`Everyone`/`Authenticated Users`.
`configure-service.ps1` verifies the result and fails (exit 20) otherwise.

Logs: `C:\ProgramData\VenusGuard\logs\install.log` (script) and the Inno Setup
log in `%TEMP%\Setup Log *.txt`. The enrollment code is passed to the script via
an environment variable and is never written to either log.

## Command line

```powershell
# Interactive
VenusGuardSetup-1.2.3.exe

# Silent fresh install (code from Venus Guard > Agents > Add agent; single use, 24 h)
VenusGuardSetup-1.2.3.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /CLOUDURL=https://guard.example.com /ENROLLCODE=ABCD-1234

# Silent upgrade: no parameters needed; data and enrollment are preserved
VenusGuardSetup-1.2.4.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART

# Silent uninstall keeping data / deleting data
"C:\Program Files\VenusGuard\unins000.exe" /VERYSILENT
"C:\Program Files\VenusGuard\unins000.exe" /VERYSILENT /PURGEDATA

# Repair / re-enroll after a failed configuration (elevated PowerShell)
powershell -ExecutionPolicy Bypass -File "C:\Program Files\VenusGuard\configure-service.ps1" -Mode Install -CloudUrl https://guard.example.com
```

Note: `/ENROLLCODE=` on the setup command line is visible to local
administrators in the process list while setup runs and may be kept in RMM
tooling history. Codes are single-use and expire after 24 h; revoke an unused
code in the web app if it may have leaked.

## Contract with the agent (cmd/agent)

The installer relies on exactly these agent subcommands (see the Workstream
brief / `docs/API_CONTRACT.md`):

- `venus-agent enroll -config C:\ProgramData\VenusGuard\agent.local.json -code CODE`
  — exits 0 on success, non-zero otherwise; stores the token with DPAPI under
  `C:\ProgramData\VenusGuard`. Enrollment runs as the installing administrator
  and the service runs as `NT SERVICE\VenusGuardAgent`, so `enroll` writes a
  machine-scope hand-off blob that the service re-protects with its own user
  scope on first start (verified on Windows Server 2025 in the E2E workflow).
  The camera credential vault, written by technicians with `discover vault
  -set`, uses DPAPI machine scope plus a protected per-file DACL instead, because
  user scope made it unreadable by the service (found in the E2E run).
- `venus-agent install-service` — registers service `VenusGuardAgent` pointing at
  the installed binary and the ProgramData config. The script then grants the
  service's account (`Win32_Service.StartName`) Modify on the data directory.
- `venus-agent uninstall-service`, `venus-agent status` (status output is logged;
  it must not include secrets).
- `agent.local.json` keys used: `cloud_url`, `profiles_file`, `database`, `devices`.

## Building locally (Windows)

```powershell
go build -trimpath -o bin\venus-agent.exe .\cmd\agent
& "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe" /DAppVersion=1.2.3 installer\VenusGuard.iss
# -> installer\output\VenusGuardSetup-1.2.3.exe (UNSIGNED)
```

## Code signing

Unsigned installers trigger SmartScreen warnings and cannot be distinguished
from tampered copies. **Only signed builds may be given to customers.**

1. Obtain an Authenticode code-signing certificate for *ATOVA Technologies Ltd*
   (OV or EV; EV/hardware-token certificates need a cloud HSM signing service
   such as Azure Trusted Signing or DigiCert KeyLocker instead of a PFX — adapt the
   CI step accordingly).
2. For a PFX: add repository secrets
   - `SIGNING_CERT_PFX_BASE64` — `[Convert]::ToBase64String([IO.File]::ReadAllBytes("codesign.pfx"))`
   - `SIGNING_CERT_PASSWORD`
   Restrict them to a protected `release` environment if possible.
3. CI then: imports the PFX into the runner's CurrentUser store, signs
   `venus-agent.exe` (before packaging), compiles with `/DSIGN` so Inno signs the
   setup **and** the uninstaller (`SignTool=venussign`, `SignedUninstaller=yes`),
   timestamps with RFC 3161 (`/tr http://timestamp.digicert.com /td sha256`),
   verifies (`signtool verify /pa`), and removes the certificate.
4. Without the secrets the job still succeeds but names artifacts
   `*-UNSIGNED.exe`, writes `SIGNING-STATUS.txt` and a workflow warning.

Manual signing:

```powershell
signtool sign /sha1 <THUMBPRINT> /fd sha256 /tr http://timestamp.digicert.com /td sha256 /d "Venus Guard Agent" bin\venus-agent.exe
& "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe" /DAppVersion=1.2.3 /DSIGN "/Svenussign=signtool sign /sha1 <THUMBPRINT> /fd sha256 /tr http://timestamp.digicert.com /td sha256 `$f" installer\VenusGuard.iss
signtool verify /pa /v installer\output\VenusGuardSetup-1.2.3.exe
```

Authenticode signing is separate from the **agent update signature**: the
auto-update manifest is signed with an ed25519 key (`scripts/signmanifest`,
secret `UPDATE_SIGNING_PRIVATE_KEY`) and verified by the agent against
`UPDATE_SIGNING_PUBLIC_KEY`. See `docs/SECURITY.md`.

## Manual test checklist (record results in docs/TEST_PLAN.md, W-* rows)

1. Fresh install on a clean VM: wizard validates URL/code; agent appears active in
   the web app; `icacls C:\ProgramData\VenusGuard` shows only SYSTEM,
   Administrators and the service account; a standard user cannot read the folder.
2. Wrong/expired code: clear error, log has no code, re-run of
   `configure-service.ps1` succeeds with a new code.
3. Reboot: service starts automatically (delayed auto start) and reconnects.
4. Kill the process: service recovery restarts it within 5 s.
5. Upgrade to a newer build: no prompts, service restarted, same agent ID, queued
   events delivered, `agent.local.json` edits preserved.
6. Uninstall (default): service removed, `C:\ProgramData\VenusGuard` still present;
   reinstall reuses identity without a new code.
7. Uninstall with "delete all local data": folder removed.
8. Silent install/upgrade/uninstall commands above.
9. `signtool verify /pa` on setup, uninstaller and agent (signed builds).
