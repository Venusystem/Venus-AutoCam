<#
.SYNOPSIS
  Windows end-to-end test of venus-agent as a real service (run elevated).

.DESCRIPTION
  Starts PostgreSQL, the cloud API and the Hikvision simulator on loopback,
  provisions a company through the API, then installs the agent the way a
  technician would (store device credential, enroll, install-service, start)
  and asserts through the cloud API:
    1. heartbeats arrive and every device becomes healthy
    2. a recording fault is confirmed, then resolves
    2b. the service writes its log; vault.json is not readable by ordinary users
  3. the Service Control Manager restarts a killed agent; Restart-Service works
    4. a stopped service raises "site unreachable", which resolves on start
    5. uninstall-service removes the service and keeps the data
  Everything runs in this one process tree so the background servers live for
  the whole test. Diagnostics are always printed. Exit code 0 only if all pass.

  Expects dist\{venus-agent,venus-cloud,simulator,discover}.exe and PostgreSQL
  as installed on GitHub Windows runners (service postgresql*, PGBIN, user
  postgres / password root). Not for use on a machine with real data.
#>
param(
  # Path to VenusGuardSetup-*.exe. When given, the agent is installed and
  # removed with the real Inno Setup installer (silent mode), which runs
  # configure-service.ps1 under Windows PowerShell 5.1. Without it the script
  # performs the same steps by hand (enroll, install-service).
  [string]$Installer = ''
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Cloud = 'http://127.0.0.1:8080'
$Inst = Join-Path $env:ProgramFiles 'VenusGuard'
$Data = Join-Path $env:ProgramData 'VenusGuard'
$State = Join-Path ([IO.Path]::GetTempPath()) 'venus-e2e-state.json'
$Logs = Join-Path (Get-Location) 'e2e-logs'
$Results = [System.Collections.Generic.List[string]]::new()
New-Item -ItemType Directory -Force $Logs | Out-Null

function Secret([int]$n) { -join ((1..$n) | ForEach-Object { '{0:x2}' -f (Get-Random -Maximum 256) }) }
function Mask([string]$s) { if ($env:GITHUB_ACTIONS) { Write-Host "::add-mask::$s" } }

function Invoke-Native([string]$what, [scriptblock]$cmd) {
  & $cmd
  if ($LASTEXITCODE) { throw "$what failed (exit $LASTEXITCODE)" }
}

function Driver([string[]]$a) {
  Invoke-Native "agent_e2e.py $($a[0])" { python scripts/e2e/agent_e2e.py @a }
}

function Stage([string]$name, [scriptblock]$body) {
  Write-Host "::group::$name"
  $t = [Diagnostics.Stopwatch]::StartNew()
  try {
    & $body
    $Results.Add("PASS  $name ($([int]$t.Elapsed.TotalSeconds)s)")
  } catch {
    $Results.Add("FAIL  ${name}: $($_.Exception.Message)")
    throw
  } finally {
    Write-Host '::endgroup::'
  }
}

# A silent Setup that shows a dialog waits forever for a click nobody can make,
# so every Setup/uninstall run is bounded and killed (with its child .tmp) on timeout.
function Invoke-Setup([string]$exe, [string[]]$arguments, [string]$what, [int]$timeoutSec = 300) {
  $p = Start-Process $exe -PassThru -ArgumentList $arguments
  if (-not $p.WaitForExit($timeoutSec * 1000)) {
    Get-Process | Where-Object { $_.Name -like 'VenusGuardSetup*' -or $_.Name -like 'unins*' -or $_.Name -like '_iu*' } |
      Stop-Process -Force -ErrorAction SilentlyContinue
    Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
    throw "$what did not finish within $timeoutSec s (a dialog in a silent run?); see setup logs"
  }
  # Setup and the uninstaller hand off to a temp copy (VenusGuardSetup-*.tmp,
  # _iu*.tmp); without -Wait's job tracking, make sure those finished too.
  $deadline = (Get-Date).AddSeconds(120)
  while ((Get-Process | Where-Object { $_.Name -like 'VenusGuardSetup*' -or $_.Name -like '_iu*' }) -and (Get-Date) -lt $deadline) {
    Start-Sleep 2
  }
  if ($p.ExitCode -ne 0) { throw "$what exit code $($p.ExitCode) (see setup logs and logs\install.log)" }
}

function Get-AgentId {
  $out = & (Join-Path $Inst 'venus-agent.exe') status -config $cfgPath 2>&1
  $line = $out | Where-Object { $_ -match '^Agent ID:\s+(\S+)' } | Select-Object -First 1
  if (-not $line) { throw "no agent ID in status output" }
  return ($line -replace '^Agent ID:\s+', '').Trim()
}

function Show-Diagnostics {
  Write-Host '::group::Diagnostics'
  try {
    $agent = Join-Path $Inst 'venus-agent.exe'
    foreach ($l in (Join-Path $Data 'logs\install.log'), (Join-Path $Logs 'setup.log'), (Join-Path $Logs 'setup-repair.log')) {
      if (Test-Path $l) { Write-Host "--- $l (tail)"; Get-Content $l -Tail 60 | Out-Host }
    }
    if (Test-Path $agent) {
      Write-Host '--- venus-agent status'
      & $agent status -config (Join-Path $Data 'agent.local.json') 2>&1 | Out-Host
    }
    Write-Host '--- data directory'
    if (Test-Path $Data) {
      Get-ChildItem $Data -Recurse -Force -ErrorAction SilentlyContinue | Format-Table FullName, Length | Out-Host
      icacls $Data | Out-Host
    }
    foreach ($f in @(Get-ChildItem (Join-Path $Data 'logs') -Filter *.log -ErrorAction SilentlyContinue) + @(Get-ChildItem $Logs -Filter *.log -ErrorAction SilentlyContinue)) {
      Write-Host "--- $($f.FullName) (tail)"
      Get-Content $f.FullName -Tail 80 -ErrorAction SilentlyContinue | Out-Host
    }
    Write-Host '--- Service Control Manager events for Venus'
    Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Service Control Manager' } -MaxEvents 300 -ErrorAction SilentlyContinue |
      Where-Object { $_.Message -match 'Venus' } | Format-Table TimeCreated, Id, Message -Wrap | Out-Host
  } catch {
    Write-Host "diagnostics error: $($_.Exception.Message)"
  }
  Write-Host '::endgroup::'
}

$procs = @()
$failed = $false
try {
  Stage 'Start PostgreSQL, cloud API and simulator' {
    $script:adminPw = Secret 16; $script:simPw = Secret 12
    Mask $adminPw; Mask $simPw
    $pg = Get-Service -Name 'postgresql*' | Select-Object -First 1
    if (-not $pg) { throw 'PostgreSQL service not found on this runner' }
    Set-Service -Name $pg.Name -StartupType Manual
    Start-Service -Name $pg.Name
    $env:PGPASSWORD = 'root'
    Invoke-Native 'create database' { & (Join-Path $env:PGBIN 'psql.exe') -U postgres -h 127.0.0.1 -c 'CREATE DATABASE venus_e2e' }

    $env:DATABASE_URL = 'postgres://postgres:root@127.0.0.1:5432/venus_e2e?sslmode=disable'
    $env:COOKIE_SECURE = 'false'
    $env:LISTEN_ADDR = '127.0.0.1:8080'
    $env:PLATFORM_ADMIN_EMAIL = 'root@e2e.test'
    $env:PLATFORM_ADMIN_PASSWORD = $adminPw
    Invoke-Native 'bootstrap-admin' { & dist\venus-cloud.exe -bootstrap-admin }
    $script:procs += Start-Process dist\venus-cloud.exe -PassThru -WindowStyle Hidden `
      -RedirectStandardOutput (Join-Path $Logs 'cloud.out.log') -RedirectStandardError (Join-Path $Logs 'cloud.log')
    $env:VENUS_SIM_PASSWORD = $simPw
    $script:procs += Start-Process dist\simulator.exe -ArgumentList '-listen', '127.0.0.1:8091' -PassThru -WindowStyle Hidden `
      -RedirectStandardOutput (Join-Path $Logs 'sim.out.log') -RedirectStandardError (Join-Path $Logs 'sim.log')
    Remove-Item Env:VENUS_SIM_PASSWORD
    $up = $false
    for ($i = 0; $i -lt 30 -and -not $up; $i++) {
      Start-Sleep 1
      try { $up = (Invoke-WebRequest "$Cloud/healthz" -UseBasicParsing).StatusCode -eq 200 } catch { }
    }
    if (-not $up) { throw 'cloud API did not become healthy' }
  }

  Stage 'Provision company, site and enrollment code through the API' {
    Driver @('provision', $Cloud, $State)
  }

  $script:cfgPath = Join-Path $Data 'agent.local.json'
  $script:devices = @(
    [ordered]@{ id = 'nvr-01'; name = 'Main NVR'; kind = 'nvr'; profile = 'simulator-hikvision'; address = '127.0.0.1'; credential_ref = 'sim-nvr' }
    [ordered]@{ id = 'cam-01'; name = 'Entrance'; kind = 'camera'; parent_id = 'nvr-01'; profile = 'simulator-hikvision-camera'; address = '127.0.0.1'; credential_ref = 'sim-nvr'; channel = 1 }
    [ordered]@{ id = 'cam-02'; name = 'Car park'; kind = 'camera'; parent_id = 'nvr-01'; profile = 'simulator-hikvision-camera'; address = '127.0.0.1'; credential_ref = 'sim-nvr'; channel = 2 }
  )

  if ($Installer) {
    Stage 'Silent install with the real installer (enrolls and starts the service)' {
      $code = (Get-Content $State -Raw | ConvertFrom-Json).code
      $setupLog = Join-Path $Logs 'setup.log'
      $p = Start-Process $Installer -Wait -PassThru -ArgumentList @(
        '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$setupLog`"", "/CLOUDURL=$Cloud", "/ENROLLCODE=$code")
      if ($p.ExitCode -ne 0) { throw "installer exit code $($p.ExitCode) (see setup.log and logs\install.log)" }
      foreach ($f in 'venus-agent.exe', 'discover.exe', 'configure-service.ps1') {
        if (-not (Test-Path (Join-Path $Inst $f))) { throw "installer did not install $f" }
      }
      if ((Get-Service VenusGuardAgent).Status -ne 'Running') { throw 'service not running after install' }
      if ((Get-Content (Join-Path $Data 'logs\install.log') -Raw) -match [regex]::Escape($code)) { throw 'enrollment code leaked into install.log' }
      if ((Get-Content $setupLog -Raw) -match [regex]::Escape($code)) {
        $script:Results.Add('WARN  Inno setup log contains the (single-use) enrollment code from /ENROLLCODE=')
        Write-Host '::warning::Inno setup log contains the single-use enrollment code (command line logging)'
      }
      sc.exe qc VenusGuardAgent | Out-Host
      sc.exe qfailure VenusGuardAgent | Out-Host
      icacls $Data | Out-Host
      Driver @('agent', $Cloud, $State, '120', 'reachable')
    }
    Stage 'Technician adds devices and the NVR credential, restarts the service' {
      $cfg = Get-Content $cfgPath -Raw | ConvertFrom-Json
      $cfg.devices = $devices
      $cfg | ConvertTo-Json -Depth 6 | Set-Content -Encoding utf8NoBOM $cfgPath
      Invoke-Native 'vault -set' { $simPw | & (Join-Path $Inst 'discover.exe') vault -vault (Join-Path $Data 'vault.json') -set sim-nvr -user admin }
      Restart-Service VenusGuardAgent
    }
  } else {
    Stage 'Install by hand: store credential, enroll, install-service, start' {
      New-Item -ItemType Directory -Force $Inst, $Data | Out-Null
      Copy-Item dist\venus-agent.exe, dist\discover.exe $Inst
      Copy-Item metadata\profiles.json $Data
      $cfg = [ordered]@{
        cloud_url            = $Cloud
        profiles_file        = 'profiles.json'
        database             = 'edge.db'
        update_check_minutes = -1
        devices              = $devices
      }
      $cfg | ConvertTo-Json -Depth 6 | Set-Content -Encoding utf8NoBOM $cfgPath
      # The installing administrator stores the device credential.
      Invoke-Native 'vault -set' { $simPw | & (Join-Path $Inst 'discover.exe') vault -vault (Join-Path $Data 'vault.json') -set sim-nvr -user admin }
      $code = (Get-Content $State -Raw | ConvertFrom-Json).code
      Invoke-Native 'enroll' { & (Join-Path $Inst 'venus-agent.exe') enroll -config $cfgPath -code $code -hostname e2e-runner }
      Invoke-Native 'install-service' { & (Join-Path $Inst 'venus-agent.exe') install-service -config $cfgPath }
      sc.exe qc VenusGuardAgent | Out-Host
      sc.exe qfailure VenusGuardAgent | Out-Host
      icacls $Data | Out-Host
      Start-Service VenusGuardAgent
    }
  }

  Stage 'Agent heartbeats and every device becomes healthy' {
    Driver @('agent', $Cloud, $State, '120', 'reachable')
    Driver @('wait', $Cloud, $State, '180', 'nvr-01=healthy', 'cam-01=healthy', 'cam-02=healthy')
    $import = Get-ChildItem $Data -Filter '*.import' -ErrorAction SilentlyContinue
    if ($import) { throw "token hand-off file not consumed: $($import.Name)" }
    # The service must write its own log (SCM gives it no console).
    $log = Join-Path $Data 'logs\agent.log'
    if (-not (Test-Path $log) -or (Get-Item $log).Length -eq 0) { throw 'service log is missing or empty' }
    Get-Content $log -Tail 5 | Out-Host
    # The vault must not be readable by ordinary local users.
    $vaultAcl = (icacls (Join-Path $Data 'vault.json')) -join "`n"
    Write-Host $vaultAcl
    if ($vaultAcl -match 'BUILTIN\\Users|Everyone|Authenticated Users') { throw 'vault.json is readable by a broad group' }
  }

  Stage 'Recording fault is confirmed, then resolves' {
    Invoke-WebRequest -Method Post 'http://127.0.0.1:8082/control?channel=2&recording=off' -UseBasicParsing | Out-Null
    Driver @('incident', $Cloud, $State, '180', 'cam-02', 'recording', 'confirmed')
    Invoke-WebRequest -Method Post 'http://127.0.0.1:8082/control?channel=2&recording=on' -UseBasicParsing | Out-Null
    Driver @('incident', $Cloud, $State, '240', 'cam-02', 'recording', 'resolved')
  }

  Stage 'SCM restarts a killed agent; Restart-Service keeps it working' {
    $before = (Get-CimInstance Win32_Service -Filter "Name='VenusGuardAgent'").ProcessId
    Stop-Process -Id $before -Force
    $after = 0
    for ($i = 1; $i -le 60 -and -not $after; $i++) {
      Start-Sleep 1
      $s = Get-CimInstance Win32_Service -Filter "Name='VenusGuardAgent'"
      if ($s.State -eq 'Running' -and $s.ProcessId -and $s.ProcessId -ne $before) { $after = $s.ProcessId }
    }
    if (-not $after) { throw 'SCM did not restart the agent within 60 s of a crash' }
    Write-Host "killed PID $before; SCM restarted the agent as PID $after after $i s"
    Restart-Service VenusGuardAgent
    Driver @('wait', $Cloud, $State, '120', 'nvr-01=healthy', 'cam-02=healthy')
  }

  Stage 'Stopped service raises site unreachable; start resolves it' {
    Stop-Service VenusGuardAgent
    Driver @('incident', $Cloud, $State, '360', '@agent', 'heartbeat', 'confirmed')
    Start-Service VenusGuardAgent
    Driver @('incident', $Cloud, $State, '180', '@agent', 'heartbeat', 'resolved')
  }

  if ($Installer) {
    Stage 'Upgrade: rerun the installer over the running install' {
      $before = Get-AgentId
      Invoke-Setup $Installer @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$(Join-Path $Logs 'setup-upgrade.log')`"") 'upgrade'
      if ((Get-Service VenusGuardAgent).Status -ne 'Running') { throw 'service not running after upgrade' }
      $after = Get-AgentId
      if ($after -ne $before) { throw "agent identity changed on upgrade: $before -> $after" }
      Driver @('wait', $Cloud, $State, '120', 'nvr-01=healthy', 'cam-02=healthy')
    }
    Stage 'Default uninstall keeps data; reinstall reuses the identity (no new code)' {
      $before = Get-AgentId
      $unins = Get-ChildItem $Inst -Filter 'unins*.exe' | Select-Object -First 1
      if (-not $unins) { throw 'uninstaller not found' }
      Invoke-Setup $unins.FullName @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART') 'uninstall'
      Start-Sleep 5
      if (Get-Service VenusGuardAgent -ErrorAction SilentlyContinue) { throw 'service still registered after uninstall' }
      if (Test-Path (Join-Path $Inst 'venus-agent.exe')) { throw 'program files not removed' }
      foreach ($f in 'agent.local.json', 'edge.db', 'vault.json') {
        if (-not (Test-Path (Join-Path $Data $f))) { throw "$f was removed by a default uninstall" }
      }
      # Reinstall without CLOUDURL/ENROLLCODE: the installer's Repair path.
      Invoke-Setup $Installer @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', "/LOG=`"$(Join-Path $Logs 'setup-repair.log')`"") 'reinstall'
      $after = Get-AgentId
      if ($after -ne $before) { throw "identity not reused on reinstall: $before -> $after" }
      Driver @('wait', $Cloud, $State, '150', 'nvr-01=healthy', 'cam-01=healthy', 'cam-02=healthy')
    }
    Stage 'Uninstall with /PURGEDATA=1 removes service, program files and data' {
      $unins = Get-ChildItem $Inst -Filter 'unins*.exe' | Select-Object -First 1
      Invoke-Setup $unins.FullName @('/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/PURGEDATA=1') 'purge uninstall'
      Start-Sleep 5
      if (Get-Service VenusGuardAgent -ErrorAction SilentlyContinue) { throw 'service still registered' }
      if (Test-Path (Join-Path $Inst 'venus-agent.exe')) { throw 'program files not removed' }
      $left = @(Get-ChildItem $Data -Recurse -Force -ErrorAction SilentlyContinue)
      if ($left.Count) { throw "data left after /PURGEDATA=1: $($left.FullName -join ', ')" }
    }
  } else {
    Stage 'uninstall-service removes the service and keeps the data' {
      Invoke-Native 'uninstall-service' { & (Join-Path $Inst 'venus-agent.exe') uninstall-service }
      if (Get-Service VenusGuardAgent -ErrorAction SilentlyContinue) { throw 'service still registered' }
      foreach ($f in 'agent.local.json', 'edge.db', 'vault.json') {
        if (-not (Test-Path (Join-Path $Data $f))) { throw "$f was removed by uninstall" }
      }
    }
  }
} catch {
  $failed = $true
  Write-Host "::error::$($_.Exception.Message)"
} finally {
  Show-Diagnostics
  foreach ($p in $procs) { if ($p -and -not $p.HasExited) { Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue } }
  Write-Host '=== Windows agent E2E results'
  $Results | ForEach-Object { Write-Host $_ }
  if ($env:GITHUB_STEP_SUMMARY) {
    @('### Windows agent E2E', '```') + $Results + @('```') | Add-Content $env:GITHUB_STEP_SUMMARY
  }
}
if ($failed) { exit 1 }
