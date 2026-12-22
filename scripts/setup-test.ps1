# Builds CrayonKat-Setup.exe and tries it without a window: install, install
# again over it, uninstall. CI runs it on Windows, and it works on a laptop
# with Inno Setup 6.3 or newer too (from PowerShell, in the repo folder):
#
#   pwsh scripts/setup-test.ps1
#
# It installs into this user's real folders and removes CrayonKat again at the
# end, so don't run it where CrayonKat is installed for real. It refuses to.
# The wizard pages and the questions only show without /VERYSILENT, so those
# are checked by hand.
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$app = Join-Path $env:LOCALAPPDATA 'Programs\CrayonKat'
$data = Join-Path $env:LOCALAPPDATA 'CrayonKat'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{23CDDD31-FC5A-4BC3-8B5E-89CFD451315E}_is1'
if ((Test-Path $app) -or (Test-Path $key)) {
	throw "CrayonKat is installed on this machine, not touching it"
}

function Fail($what) { throw "setup test: $what" }

# Inno Setup is on GitHub's Windows machines, and Chocolatey can add it.
$iscc = $env:ISCC
if (-not $iscc) { $iscc = Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe' }
if (-not (Test-Path $iscc)) {
	choco install innosetup --no-progress -y
	if ($LASTEXITCODE) { Fail 'installing Inno Setup' }
}

$out = Join-Path $PWD 'dist\setup-test'
New-Item -ItemType Directory -Force $out | Out-Null
go build -trimpath -ldflags '-s -w -H=windowsgui' -o "$out\CrayonKat.exe" ./cmd/crayonkat
if ($LASTEXITCODE) { Fail 'go build' }
& $iscc /Q /DAppVersion=0.0.1 "/DAppExe=$out\CrayonKat.exe" "/O$out" installer\crayonkat.iss
if ($LASTEXITCODE) { Fail "ISCC exited with $LASTEXITCODE" }
$setup = Join-Path $out 'CrayonKat-Setup.exe'
# The number fields, not the text: those are what VersionInfoVersion sets.
$v = (Get-Item $setup).VersionInfo
$got = "$($v.FileMajorPart).$($v.FileMinorPart).$($v.FileBuildPart)"
if ($got -ne '0.0.1') { Fail "the setup says version $got (text '$($v.ProductVersion)'), want 0.0.1" }

function Install {
	$p = Start-Process $setup -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART' -Wait -PassThru
	if ($p.ExitCode) { Fail "setup exited with $($p.ExitCode)" }
	if (-not (Test-Path "$app\CrayonKat.exe")) { Fail "no CrayonKat.exe in $app" }
	$entry = Get-ItemProperty $key
	if ($entry.DisplayVersion -ne '0.0.1') { Fail "Settings > Apps says $($entry.DisplayVersion)" }
	if ($entry.DisplayName -ne 'CrayonKat') { Fail "Settings > Apps calls it $($entry.DisplayName)" }
}

# Someone who used the plain download already has data. It has to survive.
$hadData = Test-Path $data
New-Item -ItemType Directory -Force $data | Out-Null
$marker = Join-Path $data 'setup-test.txt'
Set-Content $marker 'keep me'

try {
	Install
	# Running it again is how people update by hand.
	Install
	$start = Join-Path ([Environment]::GetFolderPath('Programs')) 'CrayonKat.lnk'
	if (-not (Test-Path $start)) { Fail "no Start menu entry at $start" }
	$desktop = Join-Path ([Environment]::GetFolderPath('Desktop')) 'CrayonKat.lnk'
	if (Test-Path $desktop) { Fail 'a desktop shortcut nobody asked for' }

	# What a one-click update leaves behind goes with the uninstall.
	Set-Content "$app\CrayonKat.exe.old" 'old'
	$p = Start-Process "$app\unins000.exe" -ArgumentList '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART' -Wait -PassThru
	if ($p.ExitCode) { Fail "uninstall exited with $($p.ExitCode)" }
	# The uninstaller runs from a copy of itself, so it can still be busy.
	for ($i = 0; $i -lt 60 -and (Test-Path $app); $i++) { Start-Sleep -Milliseconds 500 }
	if (Test-Path $app) { Fail "$app is still there after uninstall" }
	if (Test-Path $key) { Fail 'Settings > Apps still lists it' }
	if (Test-Path $start) { Fail 'the Start menu entry is still there' }
	# Silent uninstall never asks, so the data stays.
	if (-not (Test-Path $marker)) { Fail 'uninstall deleted the data' }
	Write-Output 'ok: install, install again and uninstall'
}
finally {
	Remove-Item $marker -ErrorAction SilentlyContinue
	if (-not $hadData) { Remove-Item $data -Recurse -ErrorAction SilentlyContinue }
}
