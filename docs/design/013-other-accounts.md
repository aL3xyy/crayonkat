# 013 — Other Windows accounts

Status: Built · Windows only

## Problem

The dashboard has no login. Its lock is that it only answers this machine. But `127.0.0.1` belongs to everyone who is logged in: while CrayonKat runs, someone with another Windows account on the same PC can open the dashboard, remove monitors, send alerts somewhere else and start an update.

## Rule

Nothing changes for the person who runs CrayonKat. No password, no link, no extra click. When it isn't clear whether someone else is asking, that person must not be locked out.

## How it works

Each visit is a connection from one program to CrayonKat. Windows knows which program that is, and which account runs it.

1. A browser connects. CrayonKat looks up the connection in Windows' list (`GetExtendedTcpTable`) and gets the process.
2. Then it decides:

| Who is asking | Answer |
|---|---|
| The same account as CrayonKat | Yes |
| A program on the same desktop, whatever its account. A browser started as administrator hides its account, and CrayonKat itself can run as an administrator while the browser is the person's own | Yes |
| A service that isn't part of Windows. Some antivirus programs pass all web traffic through one | Yes |
| A program from the Windows folder that runs in the background. BITS downloads any page for any account, tried on 2026-12-23 | No |
| A program that is already gone. It could send something and quit before anyone looks | No |
| Anyone else | No |
| Windows can't give the list at all | Yes, and the log says so |

It asks once for each connection, as soon as it arrives. Later wouldn't be safe: Windows gives the number of a program that quit to a new one, so someone could connect, hand the connection to a second program, quit the first and wait until a program of the owner gets its number. That includes the seconds while CrayonKat starts: visitors are taken and looked up from the first moment, and wait for the page after that. Someone else gets a page that says the dashboard belongs to another account on this PC. The Status page stays open for them, like for any visitor, without the addresses of the monitors and without the menu.

## Tried first

On a Windows 11 PC, without admin rights, 2026-12-23:

- The lookup found the right program and account. Median under 1 ms, slowest 0.5 ms, with 26 connections.
- The list of all processes, for the ones that can't be opened, took 2 ms (slowest 6 ms). It's only needed for those.
- `ProcessIdToSessionId` fails for processes of other accounts. `NtQuerySystemInformation` tells their desktop.
- The list of services can be read, so an antivirus can be told from a program that someone else left running in the background.

## When it's off

- **CrayonKat runs as a service** or another way without a desktop. Then its account is never the one of the person at the PC, and the check would lock everyone out.
- **Linux and macOS.** Servers there often run CrayonKat under an account of its own, and people reach it through an SSH tunnel, which is yet another account. The same check would break that.

Both keep working as today, and the usage guide says so.

## What it can't do

- Someone with admin rights can read everything on the PC anyway.
- If an antivirus passes on the web traffic of all accounts, the visits of someone else look like the antivirus, and they get in as today.
- Linux inside Windows (WSL) with "mirrored" networking may not show up in the list of connections. Then a browser in there gets a no. Not tried.
- A program that runs under the same account is trusted, as before.

## Alternatives

- **A password.** Safe, but one more thing to remember on a PC that most people use alone.
- **A secret in the address or a cookie.** The window could have it, but bookmarks and other browsers would stop working.
- **A Windows pipe instead of a port.** Browsers can't open one.

## Tasks

1. Find the account behind a connection, with tests against real connections.
2. The decision as a plain function with a table test: every row above, and "off" for a service.
3. Use it for the dashboard, the menu on the Status page and the addresses there. One lookup for each connection.
4. The page for someone else, and the usage guide.
5. Try it with a second Windows account, with a browser as administrator, and after an update.
