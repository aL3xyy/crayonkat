# 010 — A Windows installer

Status: Built, waiting for a test on Windows

## Problem

On Windows, CrayonKat is one `CrayonKat.exe`. A double-click starts it right away from the Downloads folder. There's no license page, no progress, no Start menu entry and no way to remove it from Settings > Apps. That reads like a script, not an app, and people don't trust it with their network.

## Scope

**In:**

- `CrayonKat-Setup.exe`, a setup wizard: welcome, license (MIT, "I accept"), installing with a progress bar, finish with "Start CrayonKat" ticked
- The program in its own folder, a Start menu entry, a desktop shortcut if wanted
- An entry in Settings > Apps with an uninstaller
- Running the setup over an older install updates it, without asking everything again
- The one-click update inside the app keeps working, unchanged

**Out, for now:**

- A paid code-signing certificate. Windows SmartScreen warns about the setup just like it warns about the `.exe` today, and the README keeps saying so.
- Starting with Windows. CrayonKat can run on without its window now (007), but a start at login is still a question of its own.
- An MSI for companies, and installers for macOS and Linux.

## The tool: Inno Setup

| | Inno Setup | NSIS | WiX (MSI) |
|---|---|---|---|
| Wizard with license and progress | built in, modern look | built in, older look unless themed | built in, dated look |
| Install without an admin prompt | one line | possible, more script | awkward, MSI likes machine installs |
| Wait for a running CrayonKat | built in (`AppMutex`) | a plugin | built in |
| Script | one `.iss` file, readable | its own assembly-like language | XML plus a .NET toolchain |
| Builds on | Windows | Windows and Linux | Windows |

Inno Setup is free, has been around since 1997, and many well-known apps ship with it. The release is made on the Windows laptop anyway (007), so building only on Windows costs nothing. NSIS would also build on Linux, but its script is much harder to read and review. WiX is built for companies that roll out MSIs.

Cost: Inno Setup 6.3 or newer has to be installed on the release laptop once, and `release.sh` needs it.

## Where things go

- **Program:** `%LocalAppData%\Programs\CrayonKat\CrayonKat.exe`, for this Windows user only. This is where per-user apps like VS Code's user setup go.
- **Why not Program Files:** writing there needs admin. The one-click update renames the running `.exe` and puts the new one next to it (007, "Installing"). In Program Files that would need an admin prompt on every update, or a background service with admin rights. Neither fits "seamless". The setup also asks for no admin rights itself, so there's no UAC popup at all.
- **Data stays where it is:** `%LocalAppData%\CrayonKat`, picked by the third rule in 007. The shortcut starts CrayonKat in the program folder, which has no `monitors.json`, so the second rule never picks the program folder. Program and data stay apart, so an uninstall or a broken install can't take the history with it.
- **People who already use the plain `.exe`:** the installed copy finds the same data folder, so all their monitors are there. The old `.exe` in Downloads still works, and the port lock keeps two copies from running at once. They can delete it.

## What the wizard looks like

1. **Welcome:** what CrayonKat does, why to trust it, and links to the code and the issues page. On the side the white cat looks up at the black one. It's a plain picture: an animation needed 60 lines of code in the setup.
2. **When it goes online, and why:** every company CrayonKat talks to, and for what. It doesn't say that nothing leaves the PC, because pings, update checks and alerts do. A new feature that goes online has to be added here.
3. **License:** the MIT text from `LICENSE`, "I accept" has to be picked to go on
4. **Shortcuts:** "Create a desktop shortcut", off by default
5. **Installing:** a progress bar. It's one file, so it takes a few seconds.
6. **Finish:** "Start CrayonKat" ticked

The folder page is hidden. Almost nobody changes it, and a folder without write access would break updates.

**Running the setup again over an install** skips the welcome, online, license and shortcut pages. It shows only "Ready to Install" with an Install button: Inno Setup always shows that page when no page came before it, so nothing changes without one click.

**If CrayonKat is running,** the setup and the uninstaller ask to close it first. CrayonKat makes a named mutex, `CrayonKat`, once it has the port, and Inno Setup looks for that name. Windows removes it when the program ends, even after a crash. Quitting CrayonKat yourself stops it the normal way, so the history is saved. Its window may be closed while it still runs, so the message says where Quit is. Letting the setup close it through the Restart Manager would be one click less, but how CrayonKat's window reacts to that hasn't been tried, and the history file is open.

**An older setup over a newer install** asks first, with No as the default. A one-click update can make the installed copy newer than the setup someone still has in Downloads, and an older CrayonKat may not read a history a newer one has changed.

## Updates

Nothing changes in the app's one-click update. It still downloads `CrayonKat.exe` from the signed list and swaps it in the program folder. The setup is only for the first install, or for someone who wants to reinstall.

- **The version in Settings > Apps** is written by the setup. After a one-click update it would show the old one. So every time its window opens, a release writes its version into its uninstall entry (`HKCU\...\Uninstall`, no admin needed; `golang.org/x/sys` is already a dependency). Only if that entry exists and points to the folder the program runs from, so the plain `.exe` in Downloads never changes it. Every start, not only after an update: a copy that went back to the old version after a failed update puts the old number back the same way. The id of the entry is in the setup and in the program, and a test checks that both are the same.
- **The setup is in the signed list** as a new field, `setup` (name, size, SHA-256). Older copies skip fields they don't know (007). Then anyone can check the setup they downloaded with the same keys as the program. `release.sh` builds the setup from the very `CrayonKat.exe` that goes into the list, and a list with a setup but without `CrayonKat.exe` is refused.

## Uninstall

From Settings > Apps. It removes the program folder, including leftovers of an update (`CrayonKat.exe.new`, `.old`, `.ready`), the shortcuts and the Apps entry. Then it asks: **"Also delete your monitors and history?"**, No by default. Someone who reinstalls later gets everything back. A silent uninstall never asks and keeps them.

## Release

`release.sh`, after GoReleaser has built `CrayonKat.exe`:

1. Runs Inno Setup's compiler on `installer/crayonkat.iss` with that `CrayonKat.exe` and the tag as the version
2. Checks the setup says the tag (its file version)
3. Puts the setup into the signed list and uploads it next to the others

CI builds the setup on Windows for every push and runs `scripts/setup-test.ps1`: install without a window, install again over it, uninstall, and check the program, the Start menu entry, the Apps entry and that the data stays. A broken script shows up before a release, not during one.

The README's download button points to `releases/latest/download/CrayonKat-Setup.exe`. The plain `.exe` stays in every release for the updater and for people who want no install.

## Testing

- Table tests for the new `setup` field in the list (missing in old lists, wrong name, two setups, empty, without the program) and for the Apps entry version (only for a release, only from the installed folder)
- `scripts/setup-test.ps1` in CI, see Release
- **By hand on Windows, because the cloud machine can't run it:**
  - Fresh install, then start from the finish page, the Start menu and the desktop shortcut
  - Install while the plain `.exe` from Downloads is running: is the data there
  - Run the setup with CrayonKat open: does it ask to close it, and go on after
  - Run the setup again over an install: only the Ready page, no license again
  - An older setup over a newer install: does it ask
  - A one-click update from an installed copy, then the version in Settings > Apps
  - Uninstall, once keeping the data and once deleting it
  - SmartScreen and Windows Defender on the downloaded setup

## Risks

- **SmartScreen** warns about a new unsigned setup, maybe more than about the plain `.exe`, until enough people have downloaded it.
- **Copies before the setup** don't make the mutex. A plain download from before it that's still running isn't in the program folder, so the setup doesn't replace its file, but the two would ask for the same port. The second one just opens the window of the first.
- **The two-renames gap** from 007 stays: a power cut during a one-click update can leave the program as `CrayonKat.exe.old`. Reinstalling with the setup now fixes that without losing data.
