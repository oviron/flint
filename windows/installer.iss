; The Windows installer: Flint for the current user, no administrator rights.
; The release workflow builds it from dist\windows\Flint:
;
;   iscc /DVersion=0.2.0 /DFileVersion=0.2.0 /DArch=x64 /DSource=...\dist\windows\Flint /DOutput=out windows\installer.iss
;
; The helper for the tunnel is not the installer's: the app installs it when
; the tunnel is first turned on, and "flintctl helper uninstall", run as
; administrator, removes it.

#ifndef Version
  #define Version "0.0.0-dev"
#endif
#ifndef FileVersion
  #define FileVersion "0.0.0"
#endif
#ifndef Arch
  #define Arch "x64"
#endif
#ifndef Source
  #define Source "..\dist\windows\Flint"
#endif
#ifndef Output
  #define Output "..\dist"
#endif

[Setup]
AppId={{9B4A2E71-3F8C-4D12-A65E-8C1F4E2B7D90}
AppName=Flint
AppVersion={#Version}
AppVerName=Flint {#Version}
AppPublisher=oviron
AppPublisherURL=https://github.com/oviron/flint
AppSupportURL=https://github.com/oviron/flint/issues
VersionInfoVersion={#FileVersion}
LicenseFile=..\LICENSE
DefaultDirName={localappdata}\Programs\Flint
DisableProgramGroupPage=yes
DisableDirPage=auto
PrivilegesRequired=lowest
#if Arch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif
MinVersion=10.0.19041
SetupIconFile=Flint.ico
UninstallDisplayIcon={app}\Flint.exe
UninstallDisplayName=Flint
OutputDir={#Output}
OutputBaseFilename=Flint-{#Version}-windows-{#Arch}-setup
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
; Flint.exe restores the system proxy when it is asked to close.
CloseApplications=yes
RestartApplications=no

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "ru"; MessagesFile: "compiler:Languages\Russian.isl"

[Files]
Source: "{#Source}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{userprograms}\Flint"; Filename: "{app}\Flint.exe"

[Run]
Filename: "{app}\Flint.exe"; Description: "{cm:LaunchProgram,Flint}"; Flags: nowait postinstall skipifsilent

[Code]
const RunKey = 'Software\Microsoft\Windows\CurrentVersion\Run';

{ The app updating itself runs this installer silently with /update=1 and
  quits. It comes back once the installer is done, the new version or, when
  the install failed, the one that was there. }
procedure DeinitializeSetup;
var
  App: String;
  Code: Integer;
begin
  if ExpandConstant('{param:update|0}') <> '1' then
    exit;
  try
    App := ExpandConstant('{app}\Flint.exe');
  except
    exit;
  end;
  if FileExists(App) then
    Exec(App, '', '', SW_SHOWNORMAL, ewNoWait, Code);
end;

{ Start with Windows is the app's own setting. The uninstaller clears it when
  it starts this copy, not another one, such as one unpacked from the zip. }
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Command: String;
begin
  if (CurUninstallStep = usPostUninstall) and RegQueryStringValue(HKCU, RunKey, 'Flint', Command)
    and (Pos(Lowercase(ExpandConstant('{app}\Flint.exe')), Lowercase(Command)) > 0) then
    RegDeleteValue(HKCU, RunKey, 'Flint');
end;
