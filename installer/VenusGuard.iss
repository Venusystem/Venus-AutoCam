; Inno Setup 6 template. Compile only after building Windows binary.
; Installer intentionally does NOT start an unconfigured agent.
[Setup]
AppName=Venus Guard
AppVersion=0.1.0
AppPublisher=ATOVA Technologies Ltd
DefaultDirName={autopf}\VenusGuard
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputBaseFilename=VenusGuardSetup
OutputDir=output
UninstallDisplayName=Venus Guard
[Dirs]
Name: "{commonappdata}\VenusGuard"; Permissions: admins-full
Name: "{commonappdata}\VenusGuard\metadata"
[Files]
Source: "..\bin\venus-agent.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\agent.example.json"; DestDir: "{commonappdata}\VenusGuard"; DestName: "agent.local.json"; Flags: onlyifdoesntexist
Source: "..\metadata\profiles.json"; DestDir: "{commonappdata}\VenusGuard\metadata"; Flags: onlyifdoesntexist
Source: "configure-service.ps1"; DestDir: "{app}"
[UninstallRun]
Filename: "{sys}\sc.exe"; Parameters: "stop VenusGuardAgent"; Flags: runhidden; RunOnceId: "StopGuard"
Filename: "{sys}\sc.exe"; Parameters: "delete VenusGuardAgent"; Flags: runhidden; RunOnceId: "DeleteGuard"
