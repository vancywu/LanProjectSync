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
Source: "{#SourceDir}\GeneralStore-TermHost.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceDir}\app-version.txt"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\install.ps1"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\uninstall.ps1"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\frontend\dist\*"; DestDir: "{app}\frontend\dist"; Flags: ignoreversion recursesubdirs createallsubdirs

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
Type: files; Name: "{app}\SubnetDesk-LICENCE.txt"
Type: filesandordirs; Name: "{app}\frontend"

[Code]
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Lxss, DistroName, BasePath, ManagedSuffix: String;
  Entries: TArrayOfString;
  I: Integer;
begin
  Result := '';
  if DirExists(ExpandConstant('{app}\data\integrations\ayakaleaf-pro')) or
     DirExists(ExpandConstant('{localappdata}\GeneralStore\integrations\ayakaleaf-pro')) or
     DirExists(ExpandConstant('{localappdata}\LanProjectSync-Go\integrations\ayakaleaf-pro')) or
     DirExists(ExpandConstant('{localappdata}\LanProjectSync\integrations\ayakaleaf-pro')) then
  begin
    Result := 'Ayakaleaf data is still present. Open Paper Writing in the old GeneralStore, export your papers and run Complete Uninstall before upgrading.';
    Exit;
  end;

  Lxss := 'Software\Microsoft\Windows\CurrentVersion\Lxss';
  ManagedSuffix := '\integrations\ayakaleaf-pro\wsl';
  if RegGetSubkeyNames(HKCU, Lxss, Entries) then
    for I := 0 to GetArrayLength(Entries) - 1 do
      if RegQueryStringValue(HKCU, Lxss + '\' + Entries[I], 'DistributionName', DistroName) and
         (CompareText(DistroName, 'GeneralStore-Ayakaleaf') = 0) and
         RegQueryStringValue(HKCU, Lxss + '\' + Entries[I], 'BasePath', BasePath) and
         (CompareText(Copy(BasePath, Length(BasePath) - Length(ManagedSuffix) + 1, Length(ManagedSuffix)), ManagedSuffix) = 0) then
      begin
        Result := 'The GeneralStore Ayakaleaf WSL distribution is still registered. Export your papers and run Complete Uninstall in the old GeneralStore before upgrading.';
        Exit;
      end;
end;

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

