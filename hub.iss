; Installer, built with Inno Setup: iscc /DVersion=1.2.3 hub.iss
#ifndef Version
  #define Version "0.0.0"
#endif

[Setup]
AppId={{6E0B9A53-7C0E-4B0B-9E63-2D1E7C1B5A47}
AppName=Hub
AppVersion={#Version}
AppPublisher=adm32
DefaultDirName={autopf}\Hub
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=dist
OutputBaseFilename=hub-setup
WizardStyle=modern
UninstallDisplayName=Hub

[Files]
Source: "dist\hub.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Hub"; Filename: "{app}\hub.exe"

[Registry]
; Starts with Windows
Root: HKLM; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "Hub"; ValueData: """{app}\hub.exe"" -background"; Flags: uninsdeletevalue

[Run]
; Lets devices in the home network connect, nothing from outside
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Hub"""; Flags: runhidden
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall add rule name=""Hub"" dir=in action=allow program=""{app}\hub.exe"" protocol=TCP localport=6053 remoteip=localsubnet"; Flags: runhidden
Filename: "{app}\hub.exe"; Flags: nowait runasoriginaluser

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/f /im hub.exe"; Flags: runhidden; RunOnceId: "Stop"
Filename: "{sys}\netsh.exe"; Parameters: "advfirewall firewall delete rule name=""Hub"""; Flags: runhidden; RunOnceId: "Firewall"

[Code]
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/f /im hub.exe', '', SW_HIDE, ewWaitUntilTerminated, Code);
  Result := '';
end;
