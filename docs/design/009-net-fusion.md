# 009 — Net Fusion: all your connections at once

Status: Built · Windows only

## Problem

Many people have a second way online next to their home line: a phone with mobile data, or a second router. Windows only uses one at a time. A big game update could use both.

## Scope

**In:** a Net Fusion page that spreads new connections over every line, shows how fast each one is, and measures the speed before and after.

**Out:**

- **One download over two lines.** A TCP connection belongs to one address. Splitting it needs a server on the other end that puts it together again, and CrayonKat has none.
- **Games.** Every packet would take a detour through this program.
- **Linux and Mac.** The engine can do it, but nobody has asked yet.

## How it works

The engine is [net-merge](https://github.com/net-merge/net-merge) by Rohit Mahto (MIT), copied into [internal/netmerge](../../internal/netmerge). It's copied and not imported, because its packages are internal.

1. A virtual network adapter takes all traffic to the internet. The driver is Wintun, from the WireGuard project.
2. A TCP/IP stack inside the program answers the connections that arrive there.
3. For each one it opens a real connection over the line that's the least busy for its speed, and copies the data between the two.

## Admin rights

Adding an adapter and changing routes needs admin rights. CrayonKat runs without them and should stay that way, because it serves a web page.

So a second copy of the same program does that part. Windows asks before it starts. It connects back to CrayonKat over 127.0.0.1, shows a random token, and takes two orders: on and off.

- **If CrayonKat closes or crashes,** the connection between them ends. The helper then puts everything back and stops.
- **If the helper crashes,** its adapter disappears with it, and the routes with the adapter.
- **The driver** is inside the exe. The helper checks its SHA-256 and writes it to a folder in Program Files. Next to CrayonKat.exe, any program could swap it and would get admin rights.
- **Logs** go over the connection. A file in a normal folder, written with admin rights, could be a link to any other file.

## Games

Start is refused while a game runs. When a known game starts, Net Fusion gives the traffic back, while the game is still loading. It returns 30 seconds after the game ends.

## CrayonKat's own checks

With the adapter on, a ping to the internet would be answered inside this PC, in 0 ms. So CrayonKat's own pings name the real adapter's address as their source. Checked on 2026-12-22: 24.6 ms with it on, the same as before.

Connections have the same problem. The adapter accepts every one right here, and only then asks the real server. A `tcp://` monitor would show a dead server as up, and the internet check would never notice an outage. So the monitors and that check leave by the real adapter too (`ping.Around`).

Only when Windows would have used our adapter, though. A VPN that takes some addresses, like Tailscale, has its own routes, and those come before ours. Forced onto the cable, a server behind it would be down.

## Uploads

Mobile internet often downloads well and uploads badly. The engine only looked at both added together, and gave a slow line at least every third connection. On speedtest.net the upload fell from 318 to 166 Mbit/s.

The hard part: when a connection opens, nobody knows which way it will be used, and it can't move later. Browsers even use the connections of a download again for an upload.

What it does now, once the speed test has run:

- **A line that downloads much slower gets every fourth connection to a server,** and never one of the first three. It needs only one or two to be used up, so downloads don't lose much.
- **A server that's being uploaded to** gets no new connections over a line with a slow upload, for 30 seconds.

| Ethernet and a phone, 6 connections, 2 runs each | Download | Upload |
|---|---|---|
| Every third | 342, 381 | 308, 343 |
| Every fourth, never the first three | 362, 370 | 350, 355 |

Tried and dropped: a bigger send buffer. One upload fell from about 170 to between 38 and 91 Mbit/s.

## The speed test

It measures each line alone, then all of them together, with the same number of connections every time. The server is Cloudflare's, which only allows so many big downloads in an hour.

- **If one download is refused, the whole test ends** and the last result stays. At first the others went on, and a result with only the phone in it was saved as "With Net Fusion".
- **The button waits until the time the server names.**
- **A game or turning Net Fusion off ends the test.**

## What it costs

- The exe grows from 16.3 to 21.7 MB.
- Traffic passes through one more program. A match with Net Fusion paused hasn't been measured yet, and has to be before a release.
- Uninstalling leaves the 0.4 MB driver in Program Files, because the uninstaller has no admin rights.

## Known limits

- Some sites ask to log in again, because one person comes from two addresses.
- It won't start next to a VPN, because both want all the traffic.
- Before the first speed test it doesn't know which line is slow. The one Windows would use stays the main one, and the others count as slow. In v0.4.0 they got every second connection, and with a slow phone a fresh install felt slower than without Net Fusion. If Windows likes two the same, a cable comes first, and two WiFi lines share evenly. A second line that's faster is held back until the test.
- UDP never uses a line that counts as slow. One QUIC connection can be a whole video, and which server a socket talks to isn't known when it's opened.
- A call keeps its line to itself only if another good line is free. Otherwise everything else would move to the slow one for as long as the call lasts.
