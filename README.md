<h1 align="center">CrayonKat</h1>

<p align="center"><b>Uptime monitoring on your own PC.</b></p>

<p align="center">
  <a href="https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml"><img src="https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green" alt="MIT license"></a>
  <a href="https://github.com/aL3xyy/crayonkat/commits/main"><img src="https://img.shields.io/github/last-commit/aL3xyy/crayonkat" alt="Last commit"></a>
  <a href="https://github.com/aL3xyy/crayonkat/releases/latest"><img src="https://img.shields.io/github/v/release/aL3xyy/crayonkat?label=release" alt="Latest release"></a>
  <a href="https://github.com/aL3xyy/crayonkat/releases"><img src="https://img.shields.io/github/downloads/aL3xyy/crayonkat/total" alt="Downloads"></a>
  <a href="#getting-started"><img src="https://img.shields.io/badge/runs%20on-Windows-blue" alt="Runs on Windows"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/aL3xyy/crayonkat" alt="Go version"></a>
</p>

<p align="center">
  <a href="https://github.com/aL3xyy/crayonkat/releases/latest/download/CrayonKat-Setup.exe"><img src="docs/assets/download-windows.svg" height="44" alt="Download for Windows"></a>
</p>

<p align="center">
  <img src="docs/assets/demo.gif" width="900" alt="Opening a down site on the status page, zooming into what went wrong, then Show all details: uptime, charts and outages">
</p>

CrayonKat is an open-source, self-hosted uptime monitor. Run one program on your Windows PC, add your sites from the browser, and get a status page that shows what's up, what's down and why. It's also an app for your own connection: it finds out why your internet is slow, encrypts your DNS and combines several internet connections.

<p align="center">
  <img src="docs/assets/screens/status.png" width="900" alt="The status page in light and dark: nine monitors, the headline says the shop is down, each row has a bar of its last 60 checks, uptime and response time">
</p>

### What can you monitor?

#### Websites

Checks that a site answers, how fast, and with which status code. It can also look for a text on the page, because a `200` that says "database error" isn't really up ([how](docs/usage.md#what-a-page-has-to-answer)). A slow answer shows as degraded, a redirect to another site as down.

#### Ports

Checks that a server accepts connections on a port, like a database or a mail server.

#### Game servers

Checks your ping to the city you play in. Pick the game, and the list shows every city, the fastest first. There are 209 servers for ten games. Most games' own servers don't answer pings, so for those it's another server in or near that city. Windows only for now ([how](docs/usage.md#game-servers)).

#### Domain names

Checks that a domain still resolves, so an expired domain or broken DNS is caught early.

#### Certificates

Shows a warning on the page 14 days before a certificate expires, and flags ones that are expired, untrusted or for the wrong name. With alerts on, you get a message 14, 7, 3 and 1 days before ([how](docs/usage.md#alerts)).

### What you get

#### A status page you can share

Uptime bars for the last 60 checks, response times and a clear headline that names what's broken. Click a row to see what went wrong, since when, and how fast it answered. Only names are shown, never addresses.

<p align="center">
  <a href="docs/assets/demo.mp4"><img src="docs/assets/demo-poster.png" width="900" alt="Watch the demo video: the status page, a monitor's details, adding a site, alerts and updates"></a>
  <br><sub>▶ <a href="docs/assets/demo.mp4">Watch the demo</a></sub>
</p>

<p align="center">
  <img src="docs/assets/screens/status-details-down.png" width="900" alt="A down site opened, in light and dark: connection refused, the last outage and a response-time chart where the line stops">
</p>

#### Is it you, or the server?

When a game lags, the **Connection** page shows whether it's your WiFi, your provider or the game server. It sends one tiny ping a second to your router, the internet and the servers you play on, for Valorant, CS2, Call of Duty, Fortnite, PUBG, Rainbow Six Siege, Marvel Rivals, The Finals, Deadlock and TF2. Windows only for now, and off until you press Start.

<p align="center">
  <img src="docs/assets/screens/connection.png" width="900" alt="The Connection page in light and dark: router, internet and CS2 Mumbai are all good, below them a 24-hour ping chart with a few evening spikes and a list of game servers">
</p>

- **Test a game** tells you how it would play right now on the servers nearest to you.
- **After a match** you see your ping, the spikes and what probably caused them.
- **Over time** you get a chart of the last 30 days, the best time to play and a log of internet outages.
- **Check for a detour** when a server is slower than it should be, and copy the result for your provider.
- **Where a delay starts:** it shows the ping to your provider's own network next to the ping to Cloudflare or Google. You can switch between the two.
- **Details:** your router's model and the name of your WiFi, if they're available, and who runs the game server, with its IP address.
- **VPN and DNS:** it says if your traffic goes through a VPN, like Cloudflare WARP, and which DNS you use.
- **Your layout:** drag the cards where you want them.

It never touches your games: it only reads the names of running programs, and the results stay on your computer ([how](docs/usage.md#your-connection)).

#### Net Fusion: all your internet connections at once

Use your home line and your phone together, for everything on the PC. Downloads that open many connections, like Steam, game updates and browsers, get faster. A speed test shows before and after, and two cats become one while your connections join. It pauses by itself when a game it knows starts. Windows only ([how](docs/usage.md#net-fusion)). It's built on [net-merge](https://github.com/net-merge/net-merge) by Rohit Mahto.

#### Alerts on Discord, Slack, Telegram, ntfy or a webhook

A message when a site goes down, with the reason, and one when it's back. A single failed check doesn't wake you up, and many sites going down at once is one message. If your own internet drops, CrayonKat notices and doesn't blame the sites ([how](docs/usage.md#no-internet)). You set alerts up in the dashboard, pick the words yourself and send a test message before saving ([how](docs/usage.md#alerts)).

<p align="center">
  <img src="docs/assets/screens/alerts.png" width="900" alt="The Alerts page in light and dark: Discord or Telegram, three steps to set it up, and a field for the webhook link">
</p>

#### A history that survives restarts

Uptime over 24 hours, 7 days and 30 days, every outage with its length and reason, and a 24-hour response-time chart. **Show all details** on any row opens it all on one page. It's all in one file next to your settings.

<p align="center">
  <img src="docs/assets/screens/details.png" width="900" alt="A monitor's own page in light and dark: uptime for 24 hours, 7 days and 30 days, a 24-hour chart, the last 60 checks and its response times">
</p>

#### Encrypted DNS

On Windows, the **DNS** page switches to Cloudflare, Google, Quad9 or one you add yourself. Lookups to the first three can be encrypted, over HTTPS or TLS. The page shows which of them answers your lookups. It compares how fast they are, clears the DNS cache, and one click puts back what you had ([how](docs/usage.md#dns)).

It can also send all your traffic through Cloudflare's free WARP network, or only the programs you choose over a local proxy. You don't need their app for that ([how](docs/usage.md#traffic-through-cloudflare)).

#### A dashboard to manage your sites

Add, edit and remove sites from the browser. Changes apply right away, no restart. The sidebar has every page, and the pin next to a page puts it at the top too. Drag the pages into the order you like, the tabs at the top follow. **Settings** has themes and your own color, a checkup of your line, and switches for the internet check, the update check, the animations and the cat.

<p align="center">
  <img src="docs/assets/screens/admin.png" width="900" alt="The dashboard in light and dark, listing nine monitors with their target, interval, status and an Edit button">
</p>

### Why CrayonKat

1. **One program, nothing else.** No database to set up, no Docker, no account to create.
2. **Light.** About 60 MB of memory with 4 sites, about 100 MB with 1,000 (v0.6.1 on Windows, without its window).
3. **Tells you why, not just "down".** Timeout, connection refused, DNS failure, bad certificate or an HTTP error code.
4. **Keeps up.** Check every 10 seconds or once a day. In a load test it kept 10,000 sites on schedule ([numbers](docs/development.md#performance)).
5. **Yours alone.** No tracking, and your data stays on your computer. The dashboard only opens on the machine that runs it, and on Windows only in your own account. The Windows app only installs updates with the right signature.

### Getting started

CrayonKat is made for Windows right now, the only system it's tested on. The [newest release](https://github.com/aL3xyy/crayonkat/releases/latest) also has files for macOS and Linux. They haven't been tested yet, so they may not work as expected.

- **Windows:** [download CrayonKat](https://github.com/aL3xyy/crayonkat/releases/latest/download/CrayonKat-Setup.exe) and double-click it. It installs without admin rights and has an uninstall. Windows may warn that it doesn't know the program, because it isn't signed with a paid certificate. Click **More info**, then **Run anyway**. It opens in its own window. It keeps running next to the clock when you close that, so your sites are still checked. Right-click the cat there to quit, or turn this off in Settings. If you'd rather not install anything, [CrayonKat.exe](https://github.com/aL3xyy/crayonkat/releases/latest/download/CrayonKat.exe) is the same program without the setup.
- **macOS (not tested yet):** in a terminal, `chmod +x crayonkat-darwin-arm64`, then `./crayonkat-darwin-arm64`. If macOS blocks it, allow it under **System Settings → Privacy & Security**. Use `darwin-amd64` on an Intel Mac.
- **Linux (not tested yet):** `chmod +x crayonkat-linux-amd64`, then `./crayonkat-linux-amd64`. Use `linux-arm64` on a Raspberry Pi with a 64-bit system.

Open <http://127.0.0.1:8080/admin> and add your first site. The status page is at <http://127.0.0.1:8080>. When a newer version is out, the dashboard shows a popup. In the Windows app one click installs it, elsewhere it links to the download ([what that sends](docs/usage.md#updates)).

Or build it yourself (needs [Go](https://go.dev/dl/) 1.26+):

```bash
git clone https://github.com/aL3xyy/crayonkat
cd crayonkat
go build -o crayonkat ./cmd/crayonkat
./crayonkat
```

Or run it on a server with Docker: `cp monitors.example.json monitors.json`, then `docker compose up -d` ([how](docs/usage.md#docker)).

**[Usage guide](docs/usage.md)** · **[Open it from your phone](docs/usage.md#running-crayonkat)**

### What's next

CrayonKat is early, but it works today. Coming next:

- A finished Docker image to download, so a server doesn't have to build it
- Alerts by email
- Release notes in the settings, from v1.0.0 on

## License and thanks

The names and logos of games and companies belong to their owners. They only show which game a server is for or which service is used, and CrayonKat has nothing to do with the companies behind them.

Net Fusion, the page that uses all your internet connections at once, runs on the engine of [net-merge](https://github.com/net-merge/net-merge) by Rohit Mahto. Thank you! It's MIT licensed too, and its driver is [Wintun](https://www.wintun.net) from the WireGuard project.

The tunnel on the DNS page is [WireGuard](https://www.wireguard.com)'s own Go code, and [tailscale/wf](https://github.com/tailscale/wf) keeps the DNS in it. How to get an account for it was found out by [wgcf](https://github.com/ViRb3/wgcf). CrayonKat has nothing to do with Cloudflare.

CrayonKat is [MIT licensed](LICENSE). It's a solo project, so pull requests aren't accepted. The [development guide](docs/development.md) covers building, tests and the design notes.
