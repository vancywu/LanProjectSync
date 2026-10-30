#ifndef SourceDir
  #define SourceDir AddBackslash(SourcePath) + ".."
#endif
#ifndef OutputDir
  #define OutputDir AddBackslash(SourcePath) + ".."
#endif
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

[Setup]
AppId={{B58A8F13-660A-48C4-A2E6-35ED7C4DD0C9}
AppName=GeneralStore
AppVersion={#AppVersion}
AppPublisher=Vancy
DefaultDirName={localappdata}\Programs\GeneralStore
DefaultGroupName=GeneralStore
PrivilegesRequired=lowest
ArchitecturesInstallIn64BitMode=x64
DisableProgramGroupPage=yes
UninstallDisplayIcon={app}\GeneralStore.exe
OutputDir={#OutputDir}
OutputBaseFilename=GeneralStore-Setup
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
CloseApplicationsFilter=GeneralStore.exe
RestartApplications=no
Uninstallable=yes

[Dirs]
Name: "{app}\data"; Flags: uninsneveruninstall

[Files]
Source: "{#SourceDir}\GeneralStore.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\app-version.txt"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\GeneralStore-frontend.zip"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\frontend-manifest.json"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\SubnetDesk-LICENCE.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\install.ps1"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\uninstall.ps1"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\frontend\dist\*"; DestDir: "{app}\frontend\dist"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#SourceDir}\engine\*"; DestDir: "{app}\engine"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\GeneralStore"; Filename: "{app}\GeneralStore.exe"; WorkingDir: "{app}"
Name: "{autodesktop}\GeneralStore"; Filename: "{app}\GeneralStore.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "快捷方式："; Flags: unchecked

[Run]
Filename: "{app}\GeneralStore.exe"; Description: "启动 GeneralStore"; Flags: postinstall nowait skipifsilent

[InstallDelete]
Type: files; Name: "{app}\LanProjectSync.exe"
Type: filesandordirs; Name: "{app}\engine"
Type: filesandordirs; Name: "{app}\frontend\dist"

[Code]
procedure CurStepChanged(CurStep: TSetupStep);
var
  SourceManifest, TargetManifest: string;
begin
  if CurStep = ssPostInstall then
  begin
    SourceManifest := ExpandConstant('{src}\update-manifest.json');
    TargetManifest := ExpandConstant('{app}\update-manifest.json');
    if FileExists(SourceManifest) then
      FileCopy(SourceManifest, TargetManifest, False);
  end;
end;

