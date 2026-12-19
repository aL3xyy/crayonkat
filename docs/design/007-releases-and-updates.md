# 007 — Downloads and updates

Status: In progress · version, data folder and double-click start are built, the rest isn't yet

## Problem

Trying CrayonKat needs Go, git and a terminal. Most people have none of them. And someone who has an old version never hears that there's a new one, so a fixed bug stays broken for them.

## Scope

**In (v0.1.0):**

- A version number
- Downloads for Windows, macOS and Linux, on x86-64 and (except Windows) ARM64
- A start that works with a double-click on Windows
- A daily look for a new version, which can be turned off
- An Install button on Windows

**Out, for now:**

- A window of its own instead of the browser (v0.2.0, Windows only)
- Installing from the page on macOS and Linux. They get a link. Servers are updated in their own ways (systemd, Docker), and restarting under each of them is a project of its own.
- Installing without a click. A monitor that restarts on its own at night isn't what people expect.
- A paid certificate for signing the Windows program. Windows warns about the download until then, and the README says so.

## Version

It's the git tag, and Go puts it into the program on its own (`debug.ReadBuildInfo`). There's no number in the code that someone can forget to change. A build in between tags gets a longer version with the commit in it, and never looks for updates.

`-version` prints it. The startup log and the bottom of the dashboard show it. The status page doesn't: strangers can see that one, and an old version tells them which bugs to try.

## Where the data goes

Everything is in the folder of the monitors file. It's picked in this order:

1. The folder of `-monitors`
2. The current folder, if it has a `monitors.json` or a `crayonkat.db`, so nothing moves for anyone who already uses CrayonKat
3. `%LocalAppData%\CrayonKat` on Windows, the current folder elsewhere

Without the third rule, a double-clicked download would fill the Downloads folder with files. Moving data later is harder than picking the right place now.

## Starting with a double-click

- Windows opens a console for the program. If nobody else uses that console, it was a double-click, and CrayonKat opens the browser.
- An error waits for Enter, or the window would be gone before anyone can read it.
- **A second start** opens the page of the first one. The port is taken before the history file is opened, so it works like a lock: a second CrayonKat never touches the file of the first.

## Who can publish an update

An update is a program that runs on other people's machines, so this is the part that has to be right.

- **The signing key (Ed25519) is never on GitHub.** It's on the laptop that makes the release, protected by a password. Someone who takes over the GitHub account can upload files, but no CrayonKat installs them.
- **A script on that laptop builds, signs and uploads.** Signing what GitHub built would mean trusting GitHub again.
- **A second key is kept away from that laptop,** with a password of its own, and every program knows both. If the only key was lost, nobody could ever update with a click again.
- **What's signed is a small list:** the version, and for each system the file's name, size and SHA-256. The program checks the signature before it reads anything else.
- **The list is JSON** (`release.json`, signed with `ssh-keygen -Y sign` into `release.json.sig`, namespace `crayonkat-release`). Every copy out there has to read every future list, and the first updater can't be fixed from afar. JSON skips fields it doesn't know, so a later list can carry more without old copies breaking. A hand-made text format would need its own parser and would break on the first new field. Files are keyed by `GOOS/GOARCH`, so a copy finds its own with one lookup.
- **Only a newer version counts,** and the version comes from the signed list. Otherwise an old release with a known bug could be offered again, with a signature that's still right.

What's left: someone who controls the network or the GitHub account can hide an update. They can't fake one.

## Looking for updates

Once at the start and then once a day, CrayonKat gets the signed list from the newest GitHub release. GitHub sees the IP address, like for any visit. Nothing else is sent. A switch in the dashboard turns it off.

## Installing

1. The click starts the download in the background, and the page shows how far it is. It can't be one long request, because the server ends those after 10 seconds.
2. The size, the SHA-256 and the signature are checked. A file that isn't right is deleted.
3. CrayonKat stops like it always does and closes the history file. Then it copies that file. A copy from before could miss the newest data.
4. It renames its own file to `.old`, puts the new one in its place and starts it. Windows doesn't let a running program be overwritten, but it can be renamed.
5. **The old one waits for 30 seconds** until the new one answers with its version. If it doesn't, the old one puts the program and the history back and starts again. Nobody should lose their monitoring because of an update, least of all someone who doesn't know what a terminal is.

## Testing

- The order of the folders, the second start and the version as table tests
- The signed list: a wrong signature, the second key, an older version, a file that's too long, too short or changed
- Installing and going back, with small real programs in a temporary folder
- **By hand on a real Windows machine** before v0.1.0: a normal update, a wrong signature, a cut-off download and a new version that crashes at the start. The first updater can't be fixed from afar, so v0.1.1 follows right after, to try it for real.

## Risks

- **Windows may warn about the download or block it,** because it isn't signed with a paid certificate. An antivirus may not like a program that replaces itself. Both have to be tried on a real machine.
- **macOS blocks unsigned downloads** until they're allowed by hand, and nobody has tried it there yet.
- **Closing the console window** gives CrayonKat about 5 seconds before Windows ends it. The last seconds of history can be lost.
