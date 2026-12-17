# Run elevated after editing agent.local.json. Use a unique token copied from cloud provisioning.
$ErrorActionPreference = 'Stop'
$dir = Join-Path $env:ProgramData 'VenusGuard'
$exe = Join-Path $PSScriptRoot 'venus-agent.exe'
$config = Join-Path $dir 'agent.local.json'
$token = Join-Path $dir 'agent.token'
if (!(Test-Path $exe) -or !(Test-Path $config)) { throw 'Agent or configuration missing' }
if (Get-Service VenusGuardAgent -ErrorAction SilentlyContinue) { throw 'Service exists; stop and review configuration manually' }
# Restrict directory ACL before writing secret; SYSTEM, Administrators, LocalService.
& icacls $dir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' '*S-1-5-19:(OI)(CI)M' /T
if ($LASTEXITCODE -ne 0) { throw 'ACL configuration failed' }
$secure = Read-Host 'Enter site agent token' -AsSecureString
$ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
try {
 $plain = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
 if ($plain.Length -lt 32) { throw 'Token must be at least 32 characters' }
 [IO.File]::WriteAllText($token,$plain,(New-Object Text.UTF8Encoding($false)))
} finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr); $plain = $null }
$bin = '"' + $exe + '" -config "' + $config + '" -token-file "' + $token + '"'
& sc.exe create VenusGuardAgent binPath= $bin start= auto obj= 'NT AUTHORITY\LocalService'
if ($LASTEXITCODE -ne 0) { throw 'Service registration failed' }
& sc.exe failure VenusGuardAgent reset= 86400 actions= restart/5000/restart/15000/restart/60000
Start-Service VenusGuardAgent
