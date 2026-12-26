# 007 — Downloads and updates

Status: In progress · everything for v0.1.0 is done. For v0.2.0: a window of its own on Windows and the Install button, both built

## Problem

Trying CrayonKat needs Go, git and a terminal. Most people have none of them. And someone who has an old version never hears that there's a new one, so a fixed bug stays broken for them.

## Scope

**In (v0.1.0):**

- A version number
- Downloads for Windows, macOS and Linux, on x86-64 and (except Windows) ARM64
- A start that works with a double-click on Windows
- A look for a new version every 6 hours, which can be turned off
- A notice in the dashboard with a download link when there is one

**Out, for now:**

- **The Install button.** It came with v0.2.0, see "Installing".
- A setup wizard for Windows. It came later, see [010](010-windows-installer.md).
- Installing from the page on macOS and Linux. They get a link. Servers are updated in their own ways (systemd, Docker), and restarting under each of them is a project of its own.
- Installing without a click. A monitor that restarts on its own at night isn't what people expect.
- A paid certificate for signing the Windows program. Windows warns about the download until then, and the README says so.

## Version

It's the git tag, and Go puts it into the program on its own (`debug.ReadBuildInfo`). There's no number in the code that someone can forget to change. A build in between tags gets a longer version with the commit in it, and never looks for updates.

`-version` and the startup log have it in full. The pages show a short one: "0.2.1 Beta" for a release, "0.2.2 Dev" for a build on the way to the next. Everything before 1.0.0 is Beta.

The Windows download is just `CrayonKat.exe`. The others keep the system in their name, because there are two of each. A copy that updates itself keeps the file name it has.

The bottom of the dashboard shows the version. The status page doesn't, except in the gear menu's popup, which only someone at the same computer gets: strangers can see that page, and an old version tells them which bugs to try.

## Where the data goes

Everything is in the folder of the monitors file. It's picked in this order:

1. The folder of `-monitors`
2. The current folder, if it has a `monitors.json` or a `crayonkat.db`, so nothing moves for anyone who already uses CrayonKat
3. `%LocalAppData%\CrayonKat` on Windows, the current folder elsewhere

Without the third rule, a double-clicked download would fill the Downloads folder with files. Moving data later is harder than picking the right place now.

## Starting with a double-click (up to v0.1.2)

- Windows opens a console for the program. If nobody else uses that console, it was a double-click, and CrayonKat opens the browser.
- An error waits for Enter, or the window would be gone before anyone can read it.
- **A second start** opens the page of the first one. The port is taken before the history file is opened, so it works like a lock: a second CrayonKat never touches the file of the first.

## A window of its own (v0.2.0, Windows)

With v0.1 people closed the browser tab and couldn't tell that CrayonKat was still running. Now it's one window, and what you see is what runs.

- **Closing the window leaves an icon next to the clock, and CrayonKat goes on** (after v0.3.0). Until then closing stopped CrayonKat, so nothing was checked and no alert went out until it was opened again. A monitor that stops when its window is closed misses what it's there for.
  - **People have to know that it still runs:** the first time, Windows shows a message that says so and where the icon is. A right-click on it has Quit, and a switch in the settings brings back the old way.
  - **No icon, no running on.** If Windows can't show the icon, closing stops CrayonKat like before, and a window that's already closed comes back. Otherwise it would run where nobody can stop it.
  - **WebView2 ends with the window** (after v0.4.1). Before, the window was only hidden and kept its memory. Measured on one laptop with Windows 11: 193 MB in 6 processes with v0.4.1 closed, none now. CrayonKat itself stays at about 60 MB.
  - **The icon has a small window of its own** that nobody sees. Windows sends the clicks there, so it can't be the one that closes.
  - **Cost:** a click makes a new window, which takes about half a second. It opens in the same place and on the same page, but something typed and not saved is gone.
- **The page is drawn by WebView2,** through [go-webview2](https://github.com/jchv/go-webview2). It's part of Windows 11 and needs no C compiler, so one laptop still builds for every system. Bringing a browser along, like Electron does, would add more than 100 MB. WebView2 runs in processes of its own, which end with CrayonKat.
- **The same local server as before** is behind it, so every page and every security rule stays the same. Links to other sites open in the real browser.
- **The download is built as a desktop program,** so no console opens. The log goes to a file with a size limit, an error at the start is shown in a box, and `-version` connects to the terminal it was started from.
- **The port stays taken until the history is saved.** Closing and opening again quickly would otherwise put two CrayonKats on one history file. The second one waits for the first.
- **No WebView2:** the page opens in the browser, and a small box stays open to stop CrayonKat. Something has to be there to close.
- **Windows shutting down** stops it like Quit does. It gets up to 4.5 seconds to save the history, because Windows shows a warning after 5.

## Who can publish an update

An update is a program that runs on other people's machines, so this is the part that has to be right.

- **The signing key (Ed25519) is never on GitHub.** It's on the laptop that makes the release, protected by a password. Someone who takes over the GitHub account can upload files, but no CrayonKat trusts them.
- **A script on that laptop builds, signs and uploads** (`scripts/release.sh`). Signing what GitHub built would mean trusting GitHub again. [GoReleaser](https://goreleaser.com/) does the building and the draft release, from `.goreleaser.yaml`, so only the signing is ours. The script refuses to start unless main is clean, pushed and green in CI, and refuses to sign unless the built program reports exactly the tag.
- **A second key is kept away from that laptop,** with a password of its own, and every program knows both. If the only key was lost, nobody could ever update with a click again.
- **What's signed is a small list:** the version, and for each system the file's name, size and SHA-256. The program checks the signature before it reads anything else.
- **The list is JSON** (`release.json`, signed with `ssh-keygen -Y sign` into `release.json.sig`, namespace `crayonkat-release`). Every copy out there has to read every future list, and the first updater can't be fixed from afar. JSON skips fields it doesn't know, so a later list can carry more without old copies breaking. A hand-made text format would need its own parser and would break on the first new field. Files are keyed by `GOOS/GOARCH`, so a copy finds its own with one lookup.
- **What's new is in the list too** (`notes`, from v0.2.1 on). The points come from `CHANGELOG.md`, and the release script stops without them. They're signed like the rest, so nobody can put words into the popup. Older copies skip the field.
- **Only a newer version counts,** and the version comes from the signed list. Otherwise an old release with a known bug could be offered again, with a signature that's still right.

What's left: someone who controls the network or the GitHub account can hide an update. They can't fake one.

### If a key is stolen

A thief needs both the key and the GitHub account. Copies only look at the newest GitHub release, so a key alone reaches nobody, and the account alone can't sign. That's why the account has two-factor login and the key has a password: one of them failing isn't enough.

If the release key is stolen, or the laptop with it is:

1. Make a new key and bring the spare's private half to the laptop.
2. Release a version that knows the spare and the new key, and no longer the stolen one. Sign it with the spare.
3. Copies that install it stop trusting the stolen key.
4. The spare isn't spare anymore: make a new one, keep it away from the laptop, and release once more so copies know it.
5. Say on the GitHub page what happened and which versions are safe.

This has limits. A copy that already installed something the thief signed can't be helped from afar. And the thief can make up a very high version like v99.0.0, so step 2 only helps if it comes first. Noticing fast matters more than any of the steps: a release nobody made, or a login nobody did.

[TUF](https://theupdateframework.io/) handles this better: signed lists expire, keys are replaced by other keys, and several people have to sign. That's built for teams and big projects. For one person these steps and the two-factor login are enough, and the gap is written down here.

## Looking for updates

Once at the start and then every 6 hours, CrayonKat gets the signed list from the newest GitHub release. GitHub sees the IP address, like for any visit. Nothing else is sent. A switch in the dashboard turns it off.

If the list is signed and newer, the dashboard shows the new version and a link to its GitHub page. A list that fails the check shows nothing: a fake notice could send people to a fake download.

## Installing (v0.2.0, Windows)

Only in the app with its own window, where the window closes and opens again and everyone sees what happens:

1. The click starts the download in the background, and the page shows how far it is. It can't be one long request, because the server ends those after 10 seconds.
2. The size and the SHA-256 have to match the list, whose signature was checked when it was found. A file that isn't right is deleted.
3. CrayonKat stops like it always does and closes the history file. Then it copies that file. A copy from before could miss the newest data.
4. It renames its own file to `.old`, puts the new one in its place and starts it. Windows doesn't let a running program be overwritten, but it can be renamed.
5. **The old one waits for 30 seconds** until the new one has opened its window and written its version into a small file next to the program. If it doesn't, the old one puts the program and the history back and starts again. Nobody should lose their monitoring because of an update, least of all someone who doesn't know what a terminal is. If the history can't be put back, because something still holds the file, its copy stays next to it (`crayonkat.db.before-update`). When the old version can't read what the new one left, it says how to use that copy.
6. The new one deletes the old program, but only after the old one has agreed. Until then that file is the only way back.

**Why not [go-selfupdate](https://github.com/creativeprojects/go-selfupdate),** which was the plan: it swaps the file, and that's two renames. The hard part is one program watching the other and putting everything back, also the history, and no library does that.

**What can still go wrong:** a power cut between the two renames leaves the program under its `.old` name. A new version that starts fine and breaks later isn't noticed. Checks from the 30 seconds before going back are lost.

## Testing

- The order of the folders, the second start and the version as table tests
- The signed list: a wrong signature, the second key, an older version, a file that's too long, too short or changed
- The release list: wrong names, a dirty version, two files for one system
- **By hand before v0.1.0:** a snapshot build (`goreleaser release --snapshot --clean`), then v0.1.0 and a tiny v0.1.1, to see the notice appear in a real copy
- Installing and going back with small real programs in a temporary folder: one that works, crashes, hangs, has another version or isn't a program at all
- By hand with three test versions, a throwaway key and a local server instead of GitHub: a normal update, a version that crashes at the start and a changed download

## Risks

- **Windows may warn about the download or block it,** because it isn't signed with a paid certificate. An antivirus may not like a program that replaces itself. Both have to be tried on a real machine.
- **macOS blocks unsigned downloads** until they're allowed by hand, and nobody has tried it there yet.
- **Closing the console window** (a build without the desktop setting) gives CrayonKat about 5 seconds before Windows ends it. The last seconds of history can be lost.
