<#
.SYNOPSIS
  Configures, enrolls and (re)starts the Venus Guard edge agent service.

.DESCRIPTION
  Used by the installer (VenusGuard.iss) and for manual repair. Windows PowerShell 5.1+.
  Run elevated. Steps:
    1. Lock down C:\ProgramData\VenusGuard: SYSTEM + Administrators full control,
       the service account Modify, nothing else (no Users/Everyone/Authenticated Users).
    2. Create agent.local.json from the template on first install (cloud_url, local
       paths, no devices) or update cloud_url only; never overwrites other settings.
    3. Install mode: venus-agent enroll -config <cfg> -code <code>
       (the agent stores its token with DPAPI under C:\ProgramData\VenusGuard).
    4. venus-agent install-service if the service does not exist; re-apply ACL for the
       service account; set recovery actions; start the service; log `venus-agent status`.

  The enrollment code is taken from -EnrollCode, else the VG_ENROLL_CODE environment
  variable (installer), else a masked prompt. It is never written to the log.

.PARAMETER Mode
  Install  fresh install: requires CloudUrl (unless already in config) and an enrollment code.
  Upgrade  binaries were replaced: re-apply ACLs, ensure the service exists, start it.
  Repair   like Upgrade, and also updates cloud_url when -CloudUrl is given.

.EXAMPLE
  powershell -ExecutionPolicy Bypass -File "C:\Program Files\VenusGuard\configure-service.ps1" -Mode Install -CloudUrl https://guard.example.com

.NOTES
  Exit codes: 0 ok, 10 not elevated, 20 ACL, 30 configuration, 40 enrollment,
  50 service registration, 60 service start.
#>
[CmdletBinding()]
param(
  [ValidateSet('Install', 'Upgrade', 'Repair')]
  [string]$Mode = 'Install',
  [string]$CloudUrl = '',
  [string]$EnrollCode = '',
  [string]$LogFile = ''
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0

# Setup runs this script with Windows PowerShell 5.1. When Setup itself was
# started from PowerShell 7 (an admin terminal, an RMM tool, CI), 5.1 inherits
# a PSModulePath that lists PowerShell 7's module folders first and then fails
# to load built-in modules such as Microsoft.PowerShell.Security (seen in the
# Windows E2E run). Use the machine's own module path instead.
if ($PSVersionTable.PSEdition -ne 'Core') {
  $machinePath = [Environment]::GetEnvironmentVariable('PSModulePath', 'Machine')
  $env:PSModulePath = (@((Join-Path $PSHOME 'Modules'), $machinePath) | Where-Object { $_ }) -join ';'
}

$ServiceName = 'VenusGuardAgent'
$DataDir = Join-Path $env:ProgramData 'VenusGuard'
$Exe = Join-Path $PSScriptRoot 'venus-agent.exe'
$Config = Join-Path $DataDir 'agent.local.json'
$Template = Join-Path $PSScriptRoot 'agent.template.json'
$Profiles = Join-Path $PSScriptRoot 'metadata\profiles.json'
if (-not $LogFile) { $LogFile = Join-Path $DataDir 'logs\install.log' }

function Write-Log([string]$Message) {
  $line = '{0} [{1}] {2}' -f (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ'), $Mode, $Message
  Write-Host $line
  try {
    $dir = Split-Path $LogFile -Parent
    if (-not (Test-Path $dir)) { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    Add-Content -Path $LogFile -Value $line -Encoding UTF8
  } catch { Write-Host "(log write failed: $($_.Exception.Message))" }
}

function Fail([int]$Code, [string]$Message) {
  Write-Log "ERROR: $Message"
  exit $Code
}

function Test-Admin {
  $id = [Security.Principal.WindowsIdentity]::GetCurrent()
  return (New-Object Security.Principal.WindowsPrincipal($id)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

function Invoke-Icacls([string[]]$IcaclsArgs) {
  $out = & icacls.exe @IcaclsArgs 2>&1
  if ($LASTEXITCODE -ne 0) { throw "icacls $($IcaclsArgs -join ' ') failed ($LASTEXITCODE): $out" }
}

function Get-ServiceAccount {
  $svc = Get-CimInstance -ClassName Win32_Service -Filter "Name='$ServiceName'" -ErrorAction SilentlyContinue
  if ($svc) { return $svc.StartName }
  return $null
}

# SYSTEM, Administrators full; optional service account Modify; no inherited or broad ACEs.
function Set-DataAcl([string]$ServiceAccount) {
  if (-not (Test-Path $DataDir)) { New-Item -ItemType Directory -Force -Path $DataDir | Out-Null }
  foreach ($sub in 'logs') {
    $p = Join-Path $DataDir $sub
    if (-not (Test-Path $p)) { New-Item -ItemType Directory -Force -Path $p | Out-Null }
  }
  Invoke-Icacls @($DataDir, '/setowner', '*S-1-5-32-544', '/Q')
  Invoke-Icacls @($DataDir, '/inheritance:r', '/Q')
  Invoke-Icacls @($DataDir, '/grant:r', '*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F', '/Q')
  # Remove broad principals that may have been copied as explicit ACEs.
  foreach ($sid in '*S-1-1-0', '*S-1-5-11', '*S-1-5-32-545', '*S-1-3-0', '*S-1-3-1') {
    & icacls.exe $DataDir /remove:g $sid /Q 2>&1 | Out-Null
  }
  if ($ServiceAccount -and $ServiceAccount -notmatch '^(LocalSystem|NT AUTHORITY\\SYSTEM)$') {
    Invoke-Icacls @($DataDir, '/grant:r', "$($ServiceAccount):(OI)(CI)M", '/Q')
    Write-Log "ACL: granted Modify to service account '$ServiceAccount'"
  }
  # Children inherit exactly the root ACL.
  if (Get-ChildItem -LiteralPath $DataDir -Force -ErrorAction SilentlyContinue) {
    Invoke-Icacls @("$DataDir\*", '/reset', '/T', '/C', '/Q')
  }
  # Verify.
  # .NET directly (works in 5.1 and 7) rather than Get-Acl, so verification
  # does not depend on Microsoft.PowerShell.Security loading.
  $acl = New-Object System.Security.AccessControl.DirectorySecurity -ArgumentList $DataDir, 'Access'
  $rules = $acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier])
  $bad = @($rules | Where-Object { $_.IdentityReference.Value -in @('S-1-1-0', 'S-1-5-11', 'S-1-5-32-545') })
  if ($bad.Count -gt 0) { throw "ACL verification failed: broad principals still present on $DataDir" }
  if (-not $acl.AreAccessRulesProtected) { throw "ACL verification failed: inheritance still enabled on $DataDir" }
  Write-Log "ACL: $DataDir restricted to SYSTEM, Administrators$(if ($ServiceAccount) { ", $ServiceAccount" })"
}

function Write-JsonNoBom([string]$Path, $Object) {
  $json = $Object | ConvertTo-Json -Depth 20
  $tmp = "$Path.tmp"
  [IO.File]::WriteAllText($tmp, $json, (New-Object Text.UTF8Encoding($false)))
  Move-Item -Force -LiteralPath $tmp -Destination $Path
}

function Test-CloudUrl([string]$Url) {
  return ($Url -match '^https://[^\s"]+$') -or ($Url -match '^http://(127\.0\.0\.1|localhost)(:\d+)?(/.*)?$')
}

function Set-AgentConfig {
  if (Test-Path -LiteralPath $Config) {
    $cfg = Get-Content -Raw -LiteralPath $Config | ConvertFrom-Json
    if ($CloudUrl -and ($Mode -ne 'Upgrade')) {
      if ($cfg.PSObject.Properties.Name -contains 'cloud_url') { $cfg.cloud_url = $CloudUrl }
      else { $cfg | Add-Member -NotePropertyName cloud_url -NotePropertyValue $CloudUrl }
      Write-JsonNoBom $Config $cfg
      Write-Log "config: updated cloud_url in existing $Config (other settings preserved)"
    } else {
      Write-Log "config: keeping existing $Config"
    }
    return
  }
  if (-not $CloudUrl) { throw "no existing configuration and no -CloudUrl given" }
  if (-not (Test-Path -LiteralPath $Template)) { throw "template $Template missing" }
  $cfg = Get-Content -Raw -LiteralPath $Template | ConvertFrom-Json
  $cfg.cloud_url = $CloudUrl
  $cfg.profiles_file = $Profiles
  $cfg.database = Join-Path $DataDir 'edge.db'
  # Devices are added after enrollment (cloud configuration or local edit); never ship
  # the template's simulator devices to a customer site.
  $cfg.devices = @()
  Write-JsonNoBom $Config $cfg
  Write-Log "config: created $Config"
}

function Get-EnrollCode {
  if ($EnrollCode) { return $EnrollCode }
  if ($env:VG_ENROLL_CODE) { return $env:VG_ENROLL_CODE }
  if ([Environment]::UserInteractive -and -not [Console]::IsInputRedirected) {
    $sec = Read-Host 'Enrollment code' -AsSecureString
    $ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec)
    try { return [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr) }
    finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr) }
  }
  return ''
}

# ---------------------------------------------------------------------------
if (-not (Test-Admin)) { Fail 10 'run this script from an elevated (Administrator) PowerShell' }
if (-not (Test-Path -LiteralPath $Exe)) { Fail 30 "$Exe not found" }
if ($CloudUrl) {
  $CloudUrl = $CloudUrl.Trim().TrimEnd('/')
  if (-not (Test-CloudUrl $CloudUrl)) { Fail 30 "cloud URL must start with https:// (http only for 127.0.0.1/localhost): $CloudUrl" }
}
Write-Log "start: agent $Exe, data $DataDir"

# 1. ACL before any secret is written.
try { Set-DataAcl (Get-ServiceAccount) } catch { Fail 20 $_.Exception.Message }

# 2. Configuration.
try { Set-AgentConfig } catch { Fail 30 $_.Exception.Message }

# 3. Enrollment (fresh install only).
if ($Mode -eq 'Install') {
  $code = Get-EnrollCode
  if (-not $code) { Fail 40 'no enrollment code (use -EnrollCode, VG_ENROLL_CODE or run interactively)' }
  if ($code -notmatch '^[A-Za-z0-9-]{6,64}$') { Fail 40 'enrollment code has an invalid format' }
  Write-Log 'enroll: contacting cloud (code not logged)'
  $out = & $Exe enroll -config $Config -code $code 2>&1
  $rc = $LASTEXITCODE
  $code = $null; $env:VG_ENROLL_CODE = $null
  # Agent output must never contain the token; log it for diagnostics.
  $out | ForEach-Object { Write-Log "enroll: $_" }
  if ($rc -ne 0) { Fail 40 "enrollment failed (exit $rc). Check the cloud address, outbound HTTPS and that the code is unused and less than 24h old." }
  Write-Log 'enroll: OK'
}

# 4. Service.
$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if (-not $svc) {
  Write-Log 'service: registering'
  $out = & $Exe install-service 2>&1
  $rc = $LASTEXITCODE
  $out | ForEach-Object { Write-Log "install-service: $_" }
  if ($rc -ne 0) { Fail 50 "install-service failed (exit $rc)" }
  $svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
  if (-not $svc) { Fail 50 "service $ServiceName not present after install-service" }
}

# Grant the (possibly new) service account access, then set recovery policy.
try { Set-DataAcl (Get-ServiceAccount) } catch { Fail 20 $_.Exception.Message }
& sc.exe failure $ServiceName reset= 86400 actions= restart/5000/restart/15000/restart/60000 | Out-Null
& sc.exe failureflag $ServiceName 1 | Out-Null
& sc.exe config $ServiceName start= delayed-auto | Out-Null

try {
  if ((Get-Service $ServiceName).Status -ne 'Running') { Start-Service -Name $ServiceName }
  (Get-Service $ServiceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(60))
} catch { Fail 60 "service did not start: $($_.Exception.Message). See Event Viewer > Windows Logs > Application." }
Write-Log 'service: running'

$status = & $Exe status 2>&1
$status | ForEach-Object { Write-Log "status: $_" }
Write-Log 'done'
exit 0
