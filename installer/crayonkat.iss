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
; Welcome, when it goes online, license, shortcuts, then the Next button says Install. Inno Setup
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
  OnlinePage: TWizardPage;

const
  GitHub = 'https://github.com/aL3xyy/crayonkat';

procedure OpenLink(Sender: TObject);
var
  Failed: Integer;
begin
  ShellExecAsOriginalUser('open', TNewStaticText(Sender).Hint, '', '', SW_SHOWNORMAL, ewNoWait, Failed);
end;

// AddText puts a text on the page, under the one before it, and moves Y below it.
function AddText(Page: TWinControl; Left, Width: Integer; var Y: Integer; Text: String; Gap: Integer): TNewStaticText;
begin
  Result := TNewStaticText.Create(WizardForm);
  Result.Parent := Page;
  Result.AutoSize := False;
  Result.WordWrap := True;
  Result.SetBounds(Left, Y, Width, ScaleY(13));
  Result.Caption := Text;
  Result.AdjustHeight;
  Y := Y + Result.Height + ScaleY(Gap);
end;

// AddWelcome is AddText for the first page, next to the cats.
function AddWelcome(var Y: Integer; Text: String; Gap: Integer): TNewStaticText;
begin
  Result := AddText(WizardForm.WelcomePage, WizardForm.WelcomeLabel2.Left, WizardForm.WelcomeLabel2.Width, Y, Text, Gap);
end;

procedure AddPoint(var Y: Integer; Title, Text: String);
begin
  AddWelcome(Y, Title, 2).Font.Style := [fsBold];
  AddWelcome(Y, Text, 10);
end;

// AddLink puts a link at Left, and moves Left to where the next one goes.
procedure AddLink(var Left: Integer; Y: Integer; Text, Address: String);
var
  Link: TNewStaticText;
begin
  Link := AddWelcome(Y, Text, 0);
  Link.Left := Left;
  Link.WordWrap := False;
  Link.AutoSize := True;
  Link.Font.Color := clHotLight;
  Link.Font.Style := [fsUnderline];
  Link.Cursor := crHand;
  Link.Hint := Address;
  Link.OnClick := @OpenLink;
  Left := Left + Link.Width + ScaleX(16);
end;

procedure AddOnline(var Y: Integer; Title, Text: String);
begin
  AddText(OnlinePage.Surface, 0, OnlinePage.SurfaceWidth, Y, Title, 2).Font.Style := [fsBold];
  AddText(OnlinePage.Surface, 0, OnlinePage.SurfaceWidth, Y, Text, 9);
end;

procedure InitializeWizard;
var
  X, Y: Integer;
begin
  WizardForm.WelcomeLabel1.Caption := 'Welcome to CrayonKat';
  WizardForm.WelcomeLabel1.AdjustHeight;
  WizardForm.WelcomeLabel2.Visible := False;
  Y := WizardForm.WelcomeLabel1.Top + WizardForm.WelcomeLabel1.Height + ScaleY(8);
  AddPoint(Y, 'What it does', 'CrayonKat watches your websites, ports and game servers, alerts you when one goes down, and helps you find the cause. You can also change your DNS and combine internet connections.');
  AddPoint(Y, 'Made for gamers too', 'The Connection page shows how well your internet works and when it becomes unstable. Over 200 game servers are built in.');
  AddPoint(Y, 'Light and easy to customize', 'Close the window and it keeps running next to the clock, with about 60 MB of memory and almost no CPU. Change the theme, colors and layout, and turn the animated cat on or off.');
  AddPoint(Y, 'Can I trust it?', 'All the code is open source, so anyone can check what it does. No account, no ads, no tracking, and your data stays on this PC. It installs without admin rights and only installs updates signed by CrayonKat.');
  AddWelcome(Y, 'Found a bug or missing a feature?', 3).Font.Style := [fsBold];
  X := WizardForm.WelcomeLabel2.Left;
  AddLink(X, Y, 'Report it on GitHub', GitHub + '/issues');
  AddLink(X, Y, 'Read the code', GitHub);

  // Keep it true: a new feature that goes online belongs here too.
  OnlinePage := CreateCustomPage(wpWelcome, 'When it goes online, and why', 'CrayonKat collects nothing about you. It only connects for this:');
  Y := 0;
  AddOnline(Y, 'To check your websites', 'It opens the sites and servers you add, as often as you choose. It also tests Cloudflare and Google, to know if your own internet is down.');
  AddOnline(Y, 'To watch your connection', 'Once you turn on the Connection page, it pings your router, your provider, Cloudflare or Google and the game servers in your list all the time. It knows 20 games, like Valorant, CS2, League of Legends, Call of Duty and Fortnite. If a game''s own servers don''t answer pings, it uses one from Amazon or Valve nearby. It also asks Cloudflare which of its cities answers and roughly where you are, for the route map, Valve for new server addresses and Riot for known problems. For the route map, it looks up the routers on the way with your DNS server, RIPE NCC, Globalping, Cloudflare and Team Cymru.');
  AddOnline(Y, 'To stay up to date', 'It asks GitHub every 6 hours if there''s a new version. You can turn that off in Settings.');
  AddOnline(Y, 'Only when you use it', 'Alerts go to the service you set up, like Discord, Slack, Telegram, ntfy or a webhook. Speed tests and the traffic modes on the DNS page use Cloudflare, Net Fusion tests your connections with Cloudflare and Google, and the DNS page uses Cloudflare, Google, Quad9 or the one you add. Your provider''s name comes from Cloudflare and Team Cymru, which gets part of your IP address.');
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
  Result := Installed and ((PageID = wpWelcome) or (PageID = OnlinePage.ID) or (PageID = wpLicense) or (PageID = wpSelectTasks));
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
