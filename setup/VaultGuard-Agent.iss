; VaultGuard Agent — Inno Setup Installer Script
; Build on Windows with:
;   iscc setup\VaultGuard-Agent.iss
;
; Prerequisites (build first):
;   dist\windows\VaultGuard-Agent.exe
;   dist\windows\VaultGuard-Agent-Setup-Console.exe

#ifndef MyAppVersion
  #define MyAppVersion "1.0.0"
#endif

#define MyAppName "VaultGuard Agent"
#define MyAppPublisher "VaultGuard"
#define MyAppExeName "VaultGuard-Agent.exe"

[Setup]
AppId={{8D4F6A2E-5C31-4B9E-9A1D-3E7F2C8B4A10}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
DefaultDirName={autopf}\VaultGuard\Agent
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\dist\windows
OutputBaseFilename=VaultGuard-Agent-Setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
UninstallDisplayIcon={app}\{#MyAppExeName}

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Files]
Source: "..\dist\windows\VaultGuard-Agent.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\dist\windows\VaultGuard-Agent-Setup-Console.exe"; DestDir: "{app}"; Flags: ignoreversion

[UninstallRun]
Filename: "{app}\{#MyAppExeName}"; Parameters: "-stop"; Flags: runhidden waituntilterminated; RunOnceId: "StopVaultGuardAgent"
Filename: "{app}\{#MyAppExeName}"; Parameters: "-uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "UninstallVaultGuardAgent"

[Code]
var
  EnrollPage: TInputQueryWizardPage;

function QuoteArg(const S: String): String;
var
  Res: String;
begin
  Res := S;
  StringChangeEx(Res, '"', '\"', True);
  Result := '"' + Res + '"';
end;

function ReadSavedServerURL(): String;
var
  ConfigPath: String;
  Content: AnsiString;
  Text, Key: String;
  P, StartQuote, EndQuote: Integer;
begin
  Result := '';
  ConfigPath := ExpandConstant('{commonappdata}\VaultGuard\Agent\config.json');
  if not FileExists(ConfigPath) then
    Exit;
  if not LoadStringFromFile(ConfigPath, Content) then
    Exit;
  Text := String(Content);
  Key := '"server_url"';
  P := Pos(Key, Text);
  if P = 0 then
    Exit;
  Delete(Text, 1, P + Length(Key) - 1);
  P := Pos(':', Text);
  if P = 0 then
    Exit;
  Delete(Text, 1, P);
  StartQuote := Pos('"', Text);
  if StartQuote = 0 then
    Exit;
  Delete(Text, 1, StartQuote);
  EndQuote := Pos('"', Text);
  if EndQuote = 0 then
    Exit;
  Result := Trim(Copy(Text, 1, EndQuote - 1));
end;

procedure InitializeWizard;
var
  SavedURL: String;
begin
  EnrollPage := CreateInputQueryPage(
    wpWelcome,
    'Connect to VaultGuard Server',
    'Enter your VaultGuard server URL and one-time enrollment token.',
    'Generate an enrollment token in the VaultGuard dashboard under Agents -> Add Agent. ' +
    'Leave the token blank if you are upgrading an already-enrolled machine.'
  );
  EnrollPage.Add('Server URL (e.g. https://backup.example.com/vaultguard/api):', False);
  EnrollPage.Add('Enrollment Token (leave blank to upgrade):', False);

  SavedURL := ReadSavedServerURL();
  if SavedURL <> '' then
    EnrollPage.Values[0] := SavedURL
  else
    EnrollPage.Values[0] := 'https://';
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  ServerURL: String;
begin
  Result := True;
  if CurPageID = EnrollPage.ID then
  begin
    ServerURL := Trim(EnrollPage.Values[0]);
    if (ServerURL = '') or (ServerURL = 'https://') or (ServerURL = 'http://') then
    begin
      MsgBox('Please enter a valid VaultGuard Server URL.', mbError, MB_OK);
      Result := False;
    end;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ResultCode: Integer;
begin
  Result := '';
  { Stop existing service before replacing VaultGuard-Agent.exe on upgrades. }
  Exec('sc.exe', 'stop VaultGuardAgent', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Sleep(1000);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  ServerURL, Token, ConsoleExe, AgentExe, LogFile, CmdArgs, ErrText: String;
  RawLog: AnsiString;
  ResultCode: Integer;
begin
  if CurStep <> ssPostInstall then
    Exit;

  ServerURL := Trim(EnrollPage.Values[0]);
  Token := Trim(EnrollPage.Values[1]);
  ConsoleExe := ExpandConstant('{app}\VaultGuard-Agent-Setup-Console.exe');
  AgentExe := ExpandConstant('{app}\{#MyAppExeName}');
  LogFile := ExpandConstant('{tmp}\vg-enroll.log');

  CmdArgs := '/C ""' + ConsoleExe + '" -non-interactive' +
    ' -exe ' + QuoteArg(AgentExe) +
    ' -server ' + QuoteArg(ServerURL) +
    ' -token ' + QuoteArg(Token) +
    ' > "' + LogFile + '" 2>&1"';

  if not Exec(ExpandConstant('{cmd}'), CmdArgs, '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
  begin
    MsgBox('Failed to launch enrollment helper (' + ConsoleExe + ').', mbError, MB_OK);
    Exit;
  end;

  if ResultCode <> 0 then
  begin
    ErrText := 'Enrollment / service setup failed (exit code ' + IntToStr(ResultCode) + ').';
    if LoadStringFromFile(LogFile, RawLog) then
      ErrText := ErrText + #13#10#13#10 + String(RawLog);
    MsgBox(ErrText, mbError, MB_OK);
  end;
end;
