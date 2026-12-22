; The Windows setup, CrayonKat-Setup.exe, made with Inno Setup 6. Why it's
; built this way: docs/design/010-windows-installer.md.
;
; scripts/release.sh builds it from the CrayonKat.exe it's about to sign:
;
;   ISCC /DAppVersion=0.4.0 /DAppExe=C:\path\to\CrayonKat.exe /OC:\path\to\out installer\crayonkat.iss
;
; Paths in this file are from this folder.

#ifndef AppVersion
  #error Give the version without the v, like ISCC /DAppVersion=0.4.0
#endif
#ifndef AppExe
  #error Give the program to install, like ISCC /DAppExe=C:\path\to\CrayonKat.exe
#endif

; Settings > Apps finds CrayonKat by this id, and every setup since the first
; has to use the same one, or an update would show up as a second app. The
; program has it too (appGUID in cmd/crayonkat/installed.go), and a test
; checks that both are the same.
#define AppGUID "23CDDD31-FC5A-4BC3-8B5E-89CFD451315E"
; Inno Setup reads a { as the start of a constant, so {{ is a plain {.
#define AppIdValue "{{" + AppGUID + "}"

[Setup]
AppId={#AppIdValue}
AppName=CrayonKat
AppVersion={#AppVersion}
AppVerName=CrayonKat {#AppVersion}
AppPublisher=CrayonKat
AppPublisherURL=https://github.com/aL3xyy/crayonkat
AppUpdatesURL=https://github.com/aL3xyy/crayonkat/releases
AppCopyright=Copyright (c) 2026 JL ANURAG

; For this Windows user only, so there's no admin prompt. The one-click update
; in the app renames its own program and puts the new one next to it, which
; needs a folder this user can write to. {userpf} is
; %LocalAppData%\Programs.
PrivilegesRequired=lowest
DefaultDirName={userpf}\CrayonKat
; Nobody needs to pick the folder, and one without write access would break
; updates.
DisableDirPage=yes
; One Start menu entry, no folder for it.
DisableProgramGroupPage=yes
; Welcome, license, shortcuts, then the Next button says Install. Inno Setup
; still shows the Ready page when no page came before it, as on an update, so
; there's always one Install click before files change.
DisableWelcomePage=no
DisableReadyPage=yes

LicenseFile=..\LICENSE
WizardStyle=modern
; 100%, 150% and 200% display scaling. Setup picks the one that fits.
WizardImageFile=wizard-100.bmp,wizard-150.bmp,wizard-200.bmp
WizardSmallImageFile=wizard-small-100.bmp,wizard-small-150.bmp,wizard-small-200.bmp
SetupIconFile=crayonkat.ico
UninstallDisplayIcon={app}\CrayonKat.exe
; Without this the name in Settings > Apps would have the version in it, and
; a one-click update can only change the version field.
UninstallDisplayName=CrayonKat

; CrayonKat makes a mutex with this name while it runs (markRunning in
; cmd/crayonkat/installed_windows.go). Setup and uninstall ask to close it
; first, so they never replace or delete files it has open.
AppMutex=CrayonKat
; Setup's Next page has a "Start CrayonKat" box, so nothing starts twice.
RestartApplications=no

; The same as the program: 64-bit Windows 10 or newer.
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0

OutputBaseFilename=CrayonKat-Setup
Compression=lzma2/max
SolidCompression=yes
; Shown in the setup file's properties. release.sh checks it says the tag.
VersionInfoVersion={#AppVersion}
VersionInfoProductVersion={#AppVersion}
VersionInfoProductTextVersion={#AppVersion}
VersionInfoDescription=CrayonKat Setup

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Messages]
; CrayonKat runs on when its window is closed, so closing it may not be enough.
SetupAppRunningError=CrayonKat is still running.%n%nClose its window. If its icon is still next to the clock, right-click it and choose Quit. Then click OK to continue, or Cancel to exit.
UninstallAppRunningError=CrayonKat is still running.%n%nClose its window. If its icon is still next to the clock, right-click it and choose Quit. Then click OK to continue, or Cancel to exit.

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
; The cat on the first page, see AddCat.
Source: "cat.bmp"; Flags: dontcopy
Source: "{#AppExe}"; DestDir: "{app}"; DestName: "CrayonKat.exe"; Flags: ignoreversion

[Icons]
; Started in the program folder. It has no monitors.json, so CrayonKat keeps
; its data in %LocalAppData%\CrayonKat like a double-clicked download does.
Name: "{autoprograms}\CrayonKat"; Filename: "{app}\CrayonKat.exe"; WorkingDir: "{app}"
Name: "{autodesktop}\CrayonKat"; Filename: "{app}\CrayonKat.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Run]
Filename: "{app}\CrayonKat.exe"; WorkingDir: "{app}"; Description: "{cm:LaunchProgram,CrayonKat}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; What a one-click update leaves next to the program: the download, the old
; program and the note that the new one works.
Type: files; Name: "{app}\CrayonKat.exe.new"
Type: files; Name: "{app}\CrayonKat.exe.old"
Type: files; Name: "{app}\CrayonKat.exe.ready"

[Code]
var
  Installed: Boolean;
  InstalledVersion: String;
  Cat: TBitmapImage;
  CatStep: Integer;
  CatTimer: LongWord;

const
  // cat.bmp has the frames of the app's happy cat, one under the other,
  // CatSize pixels each. Every letter is a frame, A is the first one.
  CatSize = 36;
  CatFrames = 17;
  CatOrder = 'ABACDCABECDCABACFFGGHIIIJJKLMNOOPNADAQADDCABACDC';
  CatPause = 250;
  Lime = $3DF2B5; // blue, green, red
  GitHub = 'https://github.com/aL3xyy/crayonkat';

function SetTimer(Wnd, ID, Elapse, Proc: LongWord): LongWord; external 'SetTimer@user32.dll stdcall';
function KillTimer(Wnd, ID: LongWord): Boolean; external 'KillTimer@user32.dll stdcall';
function SystemParametersInfo(Action, Param: LongWord; var Value: Integer; WinIni: LongWord): Boolean; external 'SystemParametersInfoW@user32.dll stdcall';

function SetStretchBltMode(DC: LongWord; Mode: Integer): Integer; external 'SetStretchBltMode@gdi32.dll stdcall';
function StretchBlt(ToDC: LongWord; X, Y, W, H: Integer; FromDC: LongWord; FromX, FromY, FromW, FromH: Integer; How: LongWord): Boolean; external 'StretchBlt@gdi32.dll stdcall';

// NextCatFrame slides the long picture up behind its small window.
procedure NextCatFrame(Wnd, Msg, ID, Time: LongWord);
begin
  if WizardForm.CurPageID <> wpWelcome then
    Exit;
  CatStep := (CatStep + 1) mod Length(CatOrder);
  Cat.Top := -(Ord(CatOrder[CatStep + 1]) - Ord('A')) * (Cat.Height div CatFrames);
end;

procedure AddCat;
var
  Side, Frame: TPanel;
  Small: TBitmap;
  Size, Moving: Integer;
begin
  Side := TPanel.Create(WizardForm);
  Side.Parent := WizardForm.WelcomePage;
  Side.BevelOuter := bvNone;
  Side.ParentBackground := False;
  Side.Color := Lime;
  Side.SetBounds(WizardForm.WizardBitmapImage.Left, WizardForm.WizardBitmapImage.Top, WizardForm.WizardBitmapImage.Width, WizardForm.WizardBitmapImage.Height);
  Side.Anchors := WizardForm.WizardBitmapImage.Anchors;

  // Whole multiples only, so every pixel of the cat stays a sharp square.
  Size := CatSize * (Side.Width div (CatSize + 4));
  Frame := TPanel.Create(WizardForm);
  Frame.Parent := Side;
  Frame.BevelOuter := bvNone;
  Frame.ParentBackground := False;
  Frame.Color := Lime;
  Frame.SetBounds((Side.Width - Size) div 2, Side.Height - Size, Size, Size);
  Frame.Anchors := [akLeft, akBottom];

  ExtractTemporaryFile('cat.bmp');
  Cat := TBitmapImage.Create(WizardForm);
  Cat.Parent := Frame;
  // Stretch would blur the pixels and mix in the frames next to this one, so
  // the picture is made bigger here, without smoothing.
  Small := TBitmap.Create;
  try
    Small.LoadFromFile(ExpandConstant('{tmp}\cat.bmp'));
    Cat.Bitmap.Width := Size;
    Cat.Bitmap.Height := Size * CatFrames;
    SetStretchBltMode(Cat.Bitmap.Canvas.Handle, 3); // COLORONCOLOR
    StretchBlt(Cat.Bitmap.Canvas.Handle, 0, 0, Size, Size * CatFrames, Small.Canvas.Handle, 0, 0, Small.Width, Small.Height, $00CC0020);
  finally
    Small.Free;
  end;
  Cat.SetBounds(0, 0, Size, Size * CatFrames);

  // Windows can turn animations off (SPI_GETCLIENTAREAANIMATION). Then the
  // cat sits still.
  Moving := 1;
  if SystemParametersInfo($1042, 0, Moving, 0) and (Moving = 0) then
    Exit;
  CatTimer := SetTimer(0, 0, CatPause, CreateCallback(@NextCatFrame));
end;

procedure OpenLink(Sender: TObject);
var
  Failed: Integer;
begin
  ShellExecAsOriginalUser('open', TNewStaticText(Sender).Hint, '', '', SW_SHOWNORMAL, ewNoWait, Failed);
end;

// AddText puts a text under the one before it and moves Y below it.
function AddText(var Y: Integer; Text: String; Gap: Integer): TNewStaticText;
begin
  Result := TNewStaticText.Create(WizardForm);
  Result.Parent := WizardForm.WelcomePage;
  Result.AutoSize := False;
  Result.WordWrap := True;
  Result.SetBounds(WizardForm.WelcomeLabel2.Left, Y, WizardForm.WelcomeLabel2.Width, ScaleY(13));
  Result.Caption := Text;
  Result.AdjustHeight;
  Y := Y + Result.Height + ScaleY(Gap);
end;

procedure AddPoint(var Y: Integer; Title, Text: String);
begin
  AddText(Y, Title, 2).Font.Style := [fsBold];
  AddText(Y, Text, 12);
end;

procedure AddLink(var Y: Integer; Text, Address: String);
var
  Link: TNewStaticText;
begin
  Link := AddText(Y, Text, 4);
  Link.WordWrap := False;
  Link.AutoSize := True;
  Link.Font.Color := clHotLight;
  Link.Font.Style := [fsUnderline];
  Link.Cursor := crHand;
  Link.Hint := Address;
  Link.OnClick := @OpenLink;
end;

procedure InitializeWizard;
var
  Y: Integer;
begin
  AddCat;
  WizardForm.WelcomeLabel1.Caption := 'Welcome to CrayonKat';
  WizardForm.WelcomeLabel1.AdjustHeight;
  WizardForm.WelcomeLabel2.Visible := False;
  Y := WizardForm.WelcomeLabel1.Top + WizardForm.WelcomeLabel1.Height + ScaleY(10);
  AddText(Y, 'See if the lag is your WiFi, your provider or the game server, and know when a website goes down.', 16);
  AddPoint(Y, 'Runs on your PC', 'Your monitors and history stay on this computer. No account, no ads, no tracking.');
  AddPoint(Y, 'Nothing hidden', 'It goes online only for its checks, game server info, updates and alerts you set up. All the code is open source, so anyone can look.');
  AddPoint(Y, 'Found a problem or want a feature?', 'Tell me on GitHub.');
  Y := Y - ScaleY(6);
  AddLink(Y, 'Report a problem or ask for a feature', GitHub + '/issues');
  AddLink(Y, 'See the code', GitHub);
end;

procedure DeinitializeSetup;
begin
  if CatTimer <> 0 then
    KillTimer(0, CatTimer);
end;

function UninstallKey: String;
begin
  Result := 'Software\Microsoft\Windows\CurrentVersion\Uninstall\' + Chr(123) + '{#AppGUID}' + Chr(125) + '_is1';
end;

// VersionPart takes the first number off a version like 0.4.12.
function VersionPart(var S: String): Integer;
var
  P: Integer;
begin
  P := Pos('.', S);
  if P = 0 then
  begin
    Result := StrToIntDef(S, 0);
    S := '';
  end
  else
  begin
    Result := StrToIntDef(Copy(S, 1, P - 1), 0);
    Delete(S, 1, P);
  end;
end;

// IsNewer compares numbers, not text: 0.4.10 is newer than 0.4.9.
function IsNewer(A, B: String): Boolean;
var
  I, X, Y: Integer;
begin
  Result := False;
  for I := 1 to 3 do
  begin
    X := VersionPart(A);
    Y := VersionPart(B);
    if X <> Y then
    begin
      Result := X > Y;
      Exit;
    end;
  end;
end;

function InitializeSetup: Boolean;
begin
  Result := True;
  Installed := RegKeyExists(HKCU, UninstallKey);
  if not Installed then
    Exit;
  // The app updates itself and writes its version here, so this is what
  // really runs.
  if RegQueryStringValue(HKCU, UninstallKey, 'DisplayVersion', InstalledVersion) and IsNewer(InstalledVersion, '{#AppVersion}') then
    // A newer copy may have changed the history in ways an older one can't
    // read, so going back is only on purpose.
    Result := SuppressibleMsgBox('CrayonKat ' + InstalledVersion + ' is installed, which is newer than this setup ({#AppVersion}).' + #13#10#13#10 + 'Install the older version anyway?', mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) = IDYES;
end;

// Running the setup over an install is an update: no welcome, license or
// shortcut questions again, only the Ready page with its Install button.
function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := Installed and ((PageID = wpWelcome) or (PageID = wpLicense) or (PageID = wpSelectTasks));
end;

// The monitors and the history aren't in the program folder, so uninstalling
// leaves them. Asked, with No as the default: someone who installs again gets
// everything back.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Data: String;
begin
  if CurUninstallStep <> usPostUninstall then
    Exit;
  Data := ExpandConstant('{localappdata}\CrayonKat');
  if UninstallSilent or not DirExists(Data) then
    Exit;
  if MsgBox('Also delete your monitors and history?' + #13#10#13#10 + 'They are in ' + Data + '. Keep them if you might install CrayonKat again.', mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
    if not DelTree(Data, True, True, True) then
      MsgBox('Some files in ' + Data + ' could not be deleted. You can delete the folder yourself.', mbError, MB_OK);
end;
