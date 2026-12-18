; Venus Guard edge agent installer (Inno Setup 6.4+; CI and E2E use the runner's 6.7).
;
; Build (after bin\venus-agent.exe exists):
;   ISCC.exe /DAppVersion=1.2.3 installer\VenusGuard.iss
; Signed build (CI passes these; see installer\README.md):
;   ISCC.exe /DAppVersion=1.2.3 /DSIGN "/Svenussign=signtool.exe sign /sha1 <thumb> /fd sha256 /tr http://timestamp.digicert.com /td sha256 $f" installer\VenusGuard.iss
;
; Fresh install:
;   - binaries -> {autopf}\VenusGuard (Program Files)
;   - data     -> {commonappdata}\VenusGuard (C:\ProgramData\VenusGuard), ACL: SYSTEM,
;                 Administrators and the service account only (set by configure-service.ps1)
;   - wizard page asks for the cloud URL and the one-time enrollment code, then runs
;       venus-agent enroll -config C:\ProgramData\VenusGuard\agent.local.json -code <CODE>
;       venus-agent install-service
;     and starts the service.
;   - silent: VenusGuardSetup.exe /VERYSILENT /SUPPRESSMSGBOXES /CLOUDURL=https://guard.example.com /ENROLLCODE=XXXX-XXXX
;
; Upgrade (service VenusGuardAgent already exists): no questions; the service is
; stopped, binaries replaced, service started. Data, token and vault are untouched.
;
; Uninstall: removes the service and program files. C:\ProgramData\VenusGuard
; (SQLite outbox, DPAPI token, credential vault, logs) is KEPT unless the user
; ticks "Also delete all local data" (or passes /PURGEDATA to a silent uninstall).

#ifndef AppVersion
  #define AppVersion "0.0.0-dev"
#endif
#define AppName "Venus Guard Agent"
#define ServiceName "VenusGuardAgent"
#define AgentExe "venus-agent.exe"

[Setup]
; AppId must never change: it links upgrades and the uninstaller to earlier installs.
AppId={{6B0F3C1E-5A57-4E0B-9C1D-7A3E2F4B8D21}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher=ATOVA Technologies Ltd
AppPublisherURL=https://atova.example
VersionInfoProductTextVersion={#AppVersion}
DefaultDirName={autopf}\VenusGuard
DisableDirPage=auto
DisableProgramGroupPage=yes
DisableReadyPage=no
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
OutputBaseFilename=VenusGuardSetup-{#AppVersion}
OutputDir=output
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
UninstallDisplayName={#AppName}
UninstallDisplayIcon={app}\{#AgentExe}
CloseApplications=no
RestartApplications=no
SetupLogging=yes
#ifdef SIGN
SignTool=venussign
SignedUninstaller=yes
#endif

[Dirs]
; Data directory survives uninstall unless the user opts in to deletion (see [Code]).
; Inherited ACLs are replaced by configure-service.ps1 before any secret is written.
Name: "{commonappdata}\VenusGuard"; Flags: uninsneveruninstall
Name: "{commonappdata}\VenusGuard\logs"; Flags: uninsneveruninstall

[Files]
Source: "..\bin\{#AgentExe}"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\bin\discover.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "configure-service.ps1"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\metadata\profiles.json"; DestDir: "{app}\metadata"; Flags: ignoreversion
Source: "..\agent.example.json"; DestDir: "{app}"; DestName: "agent.template.json"; Flags: ignoreversion

[UninstallRun]
; Service removal happens in [Code] (CurUninstallStepChanged) so it is ordered
; before file deletion and the data-deletion choice.

[Messages]
WelcomeLabel2=This will install [name/ver] on your computer.%n%nYou need the Venus Guard cloud address and a one-time enrollment code from Venus Guard > Agents > Add agent.

[Code]
const
  SERVICE_NAME = '{#ServiceName}';

var
  EnrollPage: TInputQueryWizardPage;
  IsUpgrade: Boolean;
  PurgeData: Boolean;

function SetEnvironmentVariable(lpName: String; lpValue: String): BOOL;
  external 'SetEnvironmentVariableW@kernel32.dll stdcall';

function DataDir(): String;
begin
  Result := ExpandConstant('{commonappdata}\VenusGuard');
end;

function ExistingConfig(): Boolean;
begin
  { Left behind by an earlier install (uninstall keeps data): allows re-using the enrollment. }
  Result := FileExists(DataDir() + '\agent.local.json');
end;

function ServiceExists(): Boolean;
var
  Code: Integer;
begin
  { sc.exe query returns 1060 when the service does not exist. }
  Result := Exec(ExpandConstant('{sys}\sc.exe'), 'query ' + SERVICE_NAME, '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
end;

function RunPowerShell(const Params: String; var Code: Integer): Boolean;
begin
  Result := Exec(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
    '-NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass ' + Params,
    '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

function StopAgentService(): Boolean;
var
  Code: Integer;
begin
  Result := True;
  if not ServiceExists() then Exit;
  Log('Stopping service ' + SERVICE_NAME);
  { Stop-Service waits for STOPPED; the agent flushes its outbox on shutdown. }
  RunPowerShell('-Command "Stop-Service -Name ' + SERVICE_NAME + ' -Force -ErrorAction Stop; ' +
    '(Get-Service ' + SERVICE_NAME + ').WaitForStatus(''Stopped'', ''00:01:00'')"', Code);
  Result := (Code = 0);
  if not Result then Log('Service stop returned ' + IntToStr(Code));
end;

function IsValidCloudUrl(const U: String): Boolean;
var
  L: String;
begin
  L := Lowercase(Trim(U));
  { HTTPS is required except for loopback development (agent enforces the same rule). }
  Result := (Pos('https://', L) = 1) or (Pos('http://127.0.0.1', L) = 1) or (Pos('http://localhost', L) = 1);
  Result := Result and (Pos(' ', L) = 0) and (Pos('"', L) = 0) and (Length(L) > 10);
end;

function IsValidCode(const C: String): Boolean;
var
  I: Integer;
  Ch: Char;
begin
  Result := Length(Trim(C)) >= 6;
  for I := 1 to Length(C) do
  begin
    Ch := C[I];
    if not (((Ch >= '0') and (Ch <= '9')) or ((Ch >= 'A') and (Ch <= 'Z')) or
            ((Ch >= 'a') and (Ch <= 'z')) or (Ch = '-')) then
      Result := False;
  end;
end;

procedure InitializeWizard();
begin
  IsUpgrade := ServiceExists();
  EnrollPage := CreateInputQueryPage(wpSelectDir,
    'Connect this site to Venus Guard',
    'Enter the cloud address and the one-time enrollment code.',
    'Create the code in the Venus Guard web app under Agents > Add agent. ' +
    'When reinstalling on a PC that kept its data, leave the code empty to reuse the existing identity. ' +
    'Codes are single-use and expire after 24 hours. Outbound HTTPS (443) to the cloud ' +
    'address is required; no inbound ports are opened.');
  EnrollPage.Add('Cloud address (e.g. https://guard.example.com):', False);
  EnrollPage.Add('Enrollment code:', False);
  EnrollPage.Values[0] := ExpandConstant('{param:CLOUDURL|}');
  EnrollPage.Values[1] := ExpandConstant('{param:ENROLLCODE|}');
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := (PageID = EnrollPage.ID) and IsUpgrade;
end;

function IsRepair(): Boolean;
begin
  { Reinstall after an uninstall that kept data: no code, existing identity. }
  Result := (not IsUpgrade) and (Trim(EnrollPage.Values[1]) = '') and ExistingConfig();
end;

{ Every message here is a SuppressibleMsgBox: a plain MsgBox is shown even with
  /SUPPRESSMSGBOXES, and in a /VERYSILENT install nobody can see or answer it, so
  Setup hangs forever (found by the Windows E2E run: silent repair hung 30 min).
  Silent installs are validated in InitializeSetup and never rejected here. }
function NextButtonClick(CurPageID: Integer): Boolean;
begin
  Result := True;
  if (CurPageID <> EnrollPage.ID) or IsUpgrade or WizardSilent() then Exit;
  if IsRepair() then
  begin
    { The cloud address is optional on repair (empty keeps the stored one). }
    if (Trim(EnrollPage.Values[0]) <> '') and not IsValidCloudUrl(EnrollPage.Values[0]) then
    begin
      SuppressibleMsgBox('Enter the cloud address starting with https://, or leave it empty to keep the current one.', mbError, MB_OK, IDOK);
      Result := False;
    end
    else if SuppressibleMsgBox('No enrollment code entered. Re-use the existing agent identity found in ' + DataDir() + '?',
              mbConfirmation, MB_YESNO, IDYES) <> IDYES then
      Result := False;
  end
  else if not IsValidCloudUrl(EnrollPage.Values[0]) then
  begin
    SuppressibleMsgBox('Enter the cloud address starting with https://', mbError, MB_OK, IDOK);
    Result := False;
  end
  else if not IsValidCode(EnrollPage.Values[1]) then
  begin
    SuppressibleMsgBox('Enter the enrollment code exactly as shown (letters, digits and dashes).', mbError, MB_OK, IDOK);
    Result := False;
  end;
end;

function InitializeSetup(): Boolean;
begin
  Result := True;
  { Silent fresh install must have both parameters; fail early with a clear log line. }
  if WizardSilent() and not ServiceExists() then
  begin
    if (not ExistingConfig()) and
       ((not IsValidCloudUrl(ExpandConstant('{param:CLOUDURL|}'))) or
        (not IsValidCode(ExpandConstant('{param:ENROLLCODE|}')))) then
    begin
      Log('Silent install requires /CLOUDURL=https://... and /ENROLLCODE=...');
      SuppressibleMsgBox('Silent install requires /CLOUDURL=https://... and /ENROLLCODE=...', mbError, MB_OK, IDOK);
      Result := False;
    end
    else if (ExpandConstant('{param:CLOUDURL|}') <> '') and
            (not IsValidCloudUrl(ExpandConstant('{param:CLOUDURL|}'))) then
    begin
      Log('/CLOUDURL must start with https://');
      SuppressibleMsgBox('/CLOUDURL must start with https://', mbError, MB_OK, IDOK);
      Result := False;
    end
    else if (ExpandConstant('{param:ENROLLCODE|}') <> '') and
            (not IsValidCode(ExpandConstant('{param:ENROLLCODE|}'))) then
    begin
      Log('/ENROLLCODE contains characters other than letters, digits and dashes');
      SuppressibleMsgBox('/ENROLLCODE contains characters other than letters, digits and dashes', mbError, MB_OK, IDOK);
      Result := False;
    end;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  IsUpgrade := ServiceExists();
  if IsUpgrade then
  begin
    if not StopAgentService() then
      Result := 'The Venus Guard Agent service could not be stopped. Stop it manually and run setup again.';
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Code: Integer;
  Params, LogFile: String;
begin
  if CurStep <> ssPostInstall then Exit;
  LogFile := DataDir() + '\logs\install.log';
  Params := '-File "' + ExpandConstant('{app}\configure-service.ps1') + '" -LogFile "' + LogFile + '"';
  if IsUpgrade then
    Params := Params + ' -Mode Upgrade'
  else if IsRepair() then
  begin
    { Reinstall after an uninstall that kept data: reuse identity, optionally new cloud URL. }
    Params := Params + ' -Mode Repair';
    if IsValidCloudUrl(EnrollPage.Values[0]) then
      Params := Params + ' -CloudUrl "' + Trim(EnrollPage.Values[0]) + '"';
  end
  else
  begin
    Params := Params + ' -Mode Install -CloudUrl "' + Trim(EnrollPage.Values[0]) + '"';
    { The code is passed through the environment, not the command line, so it does not
      appear in the Setup log or in process listings of powershell.exe. }
    SetEnvironmentVariable('VG_ENROLL_CODE', Trim(EnrollPage.Values[1]));
  end;
  WizardForm.StatusLabel.Caption := 'Configuring and starting the Venus Guard Agent service...';
  if not RunPowerShell(Params, Code) then Code := -1;
  SetEnvironmentVariable('VG_ENROLL_CODE', '');
  if Code <> 0 then
  begin
    Log('configure-service.ps1 failed with exit code ' + IntToStr(Code));
    SuppressibleMsgBox('Venus Guard Agent was installed but could not be configured (exit code ' + IntToStr(Code) + ').' + #13#10 +
      'See ' + LogFile + #13#10#13#10 +
      'Typical causes: expired or already-used enrollment code, wrong cloud address, ' +
      'no outbound HTTPS. Create a new code and run, as Administrator:' + #13#10 +
      'powershell -ExecutionPolicy Bypass -File "' + ExpandConstant('{app}\configure-service.ps1') + '" -Mode Install -CloudUrl <url>',
      mbError, MB_OK, IDOK);
  end;
end;

{ ---------- Uninstall ---------- }

function InitializeUninstall(): Boolean;
var
  Form: TSetupForm;
  Lbl: TNewStaticText;
  Chk: TNewCheckBox;
  OkBtn, CancelBtn: TNewButton;
begin
  Result := True;
  PurgeData := ExpandConstant('{param:PURGEDATA|0}') = '1';
  if Pos('/PURGEDATA', Uppercase(GetCmdTail())) > 0 then PurgeData := True;
  if UninstallSilent() then Exit;

  { Inno Setup 6.4+ signature: client width/height and keep-size flags. }
  Form := CreateCustomForm(ScaleX(420), ScaleY(170), False, False);
  try
    Form.Caption := 'Uninstall Venus Guard Agent';
    Lbl := TNewStaticText.Create(Form);
    Lbl.Parent := Form;
    Lbl.Left := ScaleX(12); Lbl.Top := ScaleY(12); Lbl.Width := Form.ClientWidth - ScaleX(24);
    Lbl.AutoSize := False; Lbl.Height := ScaleY(60); Lbl.WordWrap := True;
    Lbl.Caption := 'The agent service and program files will be removed. Local data in ' + DataDir() +
      ' (unsent events, agent identity, encrypted camera credentials, logs) is kept so the site can be ' +
      'reinstalled without re-enrolling.';
    Chk := TNewCheckBox.Create(Form);
    Chk.Parent := Form;
    Chk.Left := ScaleX(12); Chk.Top := ScaleY(84); Chk.Width := Form.ClientWidth - ScaleX(24);
    Chk.Caption := 'Also delete all local data (cannot be undone)';
    Chk.Checked := False;
    OkBtn := TNewButton.Create(Form);
    OkBtn.Parent := Form; OkBtn.Caption := 'Uninstall'; OkBtn.ModalResult := mrOk; OkBtn.Default := True;
    OkBtn.Left := Form.ClientWidth - ScaleX(180); OkBtn.Top := ScaleY(130); OkBtn.Width := ScaleX(80);
    CancelBtn := TNewButton.Create(Form);
    CancelBtn.Parent := Form; CancelBtn.Caption := 'Cancel'; CancelBtn.ModalResult := mrCancel; CancelBtn.Cancel := True;
    CancelBtn.Left := Form.ClientWidth - ScaleX(92); CancelBtn.Top := ScaleY(130); CancelBtn.Width := ScaleX(80);
    Result := Form.ShowModal() = mrOk;
    PurgeData := Chk.Checked;
  finally
    Form.Free();
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Code: Integer;
  Exe: String;
begin
  if CurUninstallStep = usUninstall then
  begin
    Exe := ExpandConstant('{app}\{#AgentExe}');
    StopAgentService();
    if FileExists(Exe) then
      Exec(Exe, 'uninstall-service', '', SW_HIDE, ewWaitUntilTerminated, Code);
    { Fallback if the agent binary is missing or failed. }
    if ServiceExists() then
      Exec(ExpandConstant('{sys}\sc.exe'), 'delete ' + SERVICE_NAME, '', SW_HIDE, ewWaitUntilTerminated, Code);
  end;
  if (CurUninstallStep = usPostUninstall) and PurgeData then
  begin
    Log('User chose to delete ' + DataDir());
    if not DelTree(DataDir(), True, True, True) then
      Log('Some files in ' + DataDir() + ' could not be deleted');
  end;
end;
