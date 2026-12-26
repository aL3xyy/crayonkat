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
  <img src="docs/assets/demo.gif" width="900" alt="A tour of CrayonKat: the Connection page, testing a game, Net Fusion, DNS, monitors, a site going down and coming back, alerts and themes">
</p>

CrayonKat is a free, open-source app that watches your websites and your own internet connection. Install it on your Windows PC and add your sites. You get a status page that shows what's up, what's down and why. It also shows where a slow connection comes from and which way your traffic takes to a game server, encrypts your DNS and combines several internet connections into one.

<p align="center">
  <img src="docs/assets/screens/status.png" width="900" alt="The Status page in light and dark: all 8 monitors are up, from GitHub and Wikipedia to example.com, each with its last 60 checks, uptime and response time">
</p>

### What can you monitor?

#### Websites

Checks that a site answers, how fast, and with which status code. It can also look for a text on the page, because a `200` that says "database error" isn't really up ([how](docs/usage.md#what-a-page-has-to-answer)). A slow answer shows as degraded, a redirect to another site as down.

#### Ports

Checks that a server accepts connections on a port, like a database or a mail server.

#### Game servers

Checks your ping to the city you play in. Pick the game, and the list shows every city, the fastest first. There are 384 servers for 20 games. Most games' own servers don't answer pings, so for those it's another server in or near that city. Windows only for now ([how](docs/usage.md#game-servers)).

| | Game | Servers | | Game | Servers |
|---|---|---:|---|---|---:|
| <img src="docs/assets/games/apex-legends.svg" width="28" alt=""> | Apex Legends | 9 | <img src="docs/assets/games/fortnite.svg" width="28" alt=""> | Fortnite | 7 |
| <img src="docs/assets/games/arc-raiders.svg" width="28" alt=""> | ARC Raiders | 15 | <img src="docs/assets/games/league-of-legends.svg" width="28" alt=""> | League of Legends | 11 |
| <img src="docs/assets/games/battlefield-6.svg" width="28" alt=""> | Battlefield 6 | 25 | <img src="docs/assets/games/marvel-rivals.svg" width="28" alt=""> | Marvel Rivals | 9 |
| <img src="docs/assets/games/cod.svg" width="28" alt=""> | Call of Duty | 21 | <img src="docs/assets/games/overwatch.svg" width="28" alt=""> | Overwatch | 10 |
| <img src="docs/assets/games/cs2.svg" width="28" alt=""> | Counter-Strike 2 | 42 | <img src="docs/assets/games/pubg.svg" width="28" alt=""> | PUBG | 19 |
| <img src="docs/assets/games/deadlock.svg" width="28" alt=""> | Deadlock | 30 | <img src="docs/assets/games/r6-siege.svg" width="28" alt=""> | Rainbow Six Siege | 12 |
| <img src="docs/assets/games/delta-force.svg" width="28" alt=""> | Delta Force | 19 | <img src="docs/assets/games/rocket-league.svg" width="28" alt=""> | Rocket League | 18 |
| <img src="docs/assets/games/dota-2.svg" width="28" alt=""> | Dota 2 | 30 | <img src="docs/assets/games/tf2.svg" width="28" alt=""> | Team Fortress 2 | 30 |
| <img src="docs/assets/games/ea-fc.svg" width="28" alt=""> | EA FC | 26 | <img src="docs/assets/games/the-finals.svg" width="28" alt=""> | The Finals | 16 |
| <img src="docs/assets/games/escape-from-tarkov.svg" width="28" alt=""> | Escape from Tarkov | 12 | <img src="docs/assets/games/valorant.svg" width="28" alt=""> | Valorant | 23 |

Counter-Strike 2, Deadlock, Dota 2, Fortnite and Team Fortress 2 have servers of their own that answer pings. The names and logos belong to the makers of the games. None of them has anything to do with CrayonKat.

#### Domain names

Checks that a domain still resolves, so an expired domain or broken DNS is caught early.

#### Certificates

Shows a warning on the page 14 days before a certificate expires, and flags ones that are expired, untrusted or for the wrong name. With alerts on, you get a message 14, 7, 3 and 1 days before ([how](docs/usage.md#alerts)).

### What you get

#### A status page you can share

The **Status** page has one row for each site, with its last 60 checks, its uptime and its response time. The headline tells you if everything is up, or names what's down. Click a row to see what went wrong, since when, and how fast the site answered before. Visitors only see the names of your sites, never the addresses.

<p align="center">
  <a href="docs/assets/demo.mp4"><img src="docs/assets/demo-poster.png" width="900" alt="Watch the demo video: every page of CrayonKat in about a minute"></a>
  <br><sub>▶ <a href="docs/assets/demo.mp4">Watch the demo</a></sub>
</p>

<p align="center">
  <img src="docs/assets/screens/status-details-down.png" width="900" alt="The Status page with example.com down and its row open, in light and dark: the connection was refused, since when, and a response time chart that turns red">
</p>

#### Is it you, or the server?

When a game lags, the **Connection** page shows whether it's your WiFi, your provider or the game server. It sends one tiny ping a second to your router, to the internet and to the servers you play on. The three boxes at the top show how each of them is doing right now, and the chart below shows the last 10 minutes, 24 hours or 30 days. It knows [20 games](#game-servers) and notices when you start one. It works on Windows only for now, and it's off until you press Start.

<p align="center">
  <img src="docs/assets/screens/connection.png" width="900" alt="The Connection page in light and dark: router, internet and CS2 Dubai are good, below them a route map from Athens to Dubai that takes a detour through Frankfurt, and a faster server with 52 ms">
</p>

- **Test a game** tells you how it would play right now on the servers nearest to you.
- **After a match** you see your ping, the spikes and what probably caused them.
- **Over time** you see the best time of day to play and a log of your internet outages.
- **Route map:** a world map shows the cities your traffic goes through on its way to the game server. Each location says how sure it is and why.
- **Detours:** if another server in the same city answers much faster, the map says so, and you can copy the result for your provider. Your last 5 games with a detour are saved with their route.
- **Where a delay starts:** it shows the ping to your provider's own network next to the ping to Cloudflare or Google. You can switch between the two.
- **Details:** your router's model and the name of your WiFi, if they're available, and who runs the game server, with its IP address.
- **VPN and DNS:** it says if your traffic goes through a VPN, like Cloudflare WARP, and which DNS you use.
- **Your layout:** drag the cards where you want them.

It never touches your games: it only reads the names of running programs. The results are saved on your computer. To locate the routers on your route, it sends their addresses to services like RIPE NCC and Globalping, which also see your IP address, like any website you open ([who gets what](docs/usage.md#your-connection)).

#### Net Fusion: all your internet connections at once

The **Net Fusion** page uses your home internet and your phone's mobile data together, for everything on the PC. Downloads that open many connections, like Steam, game updates and browsers, can get faster. The page shows what each connection is doing right now, and a speed test compares before and after. It pauses by itself when you start a game it knows. Windows only ([how](docs/usage.md#net-fusion)). It's built on [net-merge](https://github.com/net-merge/net-merge) by Rohit Mahto.

<p align="center">
  <img src="docs/assets/screens/fusion.png" width="900" alt="The Net Fusion page in light and dark: Wi-Fi and Phone combined, and a speed test with 96 Mbit/s before and 138 with Net Fusion">
</p>

#### Alerts on Discord, Slack, Telegram, ntfy or a webhook

You get a message when a site goes down, with the reason, and another one when it's back. A single failed check doesn't send one, and if many sites go down at once, you get one message for all of them. If your own internet drops, CrayonKat notices and doesn't blame the sites ([how](docs/usage.md#no-internet)). On the **Alerts** page you choose where the messages go, write your own text and send a test message before you save ([how](docs/usage.md#alerts)).

<p align="center">
  <img src="docs/assets/screens/alerts.png" width="900" alt="The Alerts page in light and dark: a list with Discord, Slack, Telegram, ntfy and Webhook">
</p>

#### A history that survives restarts

**Show all details** in an open row of the Status page takes you to the site's own page. It has the uptime for 24 hours, 7 days and 30 days, a response time chart for the last 24 hours, and past outages with their length and reason. Everything is saved in one file next to your settings, so it's still there after a restart.

<p align="center">
  <img src="docs/assets/screens/details.png" width="900" alt="The page of example.com in light and dark: down for 5 minutes, uptime for 24 hours, 7 days and 30 days, a 24-hour chart, the last 60 checks and its response times">
</p>

#### Encrypted DNS

On Windows, the **DNS** page switches to Cloudflare, Google, Quad9 or one you add yourself. Lookups to the first three can be encrypted, over HTTPS or TLS. The page shows which of them answers your lookups. It compares how fast they are, clears the DNS cache, and one click puts back what you had ([how](docs/usage.md#dns)).

It can also send all your traffic through Cloudflare's free WARP network, or only the programs you choose over a local proxy. You don't need their app for that ([how](docs/usage.md#traffic-through-cloudflare)).

<p align="center">
  <img src="docs/assets/screens/dns.png" width="900" alt="The DNS page in light and dark: DNS only over HTTPS is on, and Cloudflare is the fastest of the DNS servers with 9 ms">
</p>

#### A dashboard to manage your sites

On the **Dashboard** you add, edit and remove sites, and drag them into the order you like. Changes apply right away, without a restart.

The sidebar has every page, and the pin next to a page puts it at the top too. You can also drag the pages into your own order, and the tabs at the top follow. **Settings** has themes and your own color, a checkup of your line, and switches for the internet check, the update check, the animations and the cat.

<p align="center">
  <img src="docs/assets/screens/admin.png" width="900" alt="The Dashboard in light and dark, listing eight monitors with their address, how often they are checked, their status and an Edit button">
</p>

### Why CrayonKat

1. **One program, nothing else.** No database to set up, no Docker, no account to create.
2. **Light.** About 60 MB of memory with 4 sites, about 100 MB with 1,000 (v0.6.1 on Windows, without its window).
3. **Tells you why, not just "down".** Timeout, connection refused, DNS failure, bad certificate or an HTTP error code.
4. **Keeps up.** Check every 10 seconds or once a day. In a load test it kept 10,000 sites on schedule ([numbers](docs/development.md#performance)).
5. **Yours alone.** No tracking, and your sites, history and settings are saved on your computer. The dashboard only opens on the machine that runs it, and on Windows only in your own account. The Windows app only installs updates with the right signature.

### Getting started

CrayonKat is made for Windows right now, the only system it's tested on. The [newest release](https://github.com/aL3xyy/crayonkat/releases/latest) also has files for macOS and Linux. They haven't been tested yet, so they may not work as expected.

- **Windows:** [download CrayonKat](https://github.com/aL3xyy/crayonkat/releases/latest/download/CrayonKat-Setup.exe) and double-click it. It installs without admin rights and has an uninstall. Windows may warn that it doesn't know the program, because it isn't signed with a paid certificate. Click **More info**, then **Run anyway**. It opens in its own window. It keeps running next to the clock when you close that, so your sites are still checked. Right-click the cat there to quit, or turn this off in Settings. If you'd rather not install anything, [CrayonKat.exe](https://github.com/aL3xyy/crayonkat/releases/latest/download/CrayonKat.exe) is the same program without the setup.
- **macOS (not tested yet):** in a terminal, `chmod +x crayonkat-darwin-arm64`, then `./crayonkat-darwin-arm64`. If macOS blocks it, allow it under **System Settings → Privacy & Security**. Use `darwin-amd64` on an Intel Mac.
- **Linux (not tested yet):** `chmod +x crayonkat-linux-amd64`, then `./crayonkat-linux-amd64`. Use `linux-arm64` on a 64-bit ARM system.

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

The pictures and the video use sample data, so they say nothing about how the sites in them really do. The names and logos of games and companies belong to their owners. They only show which game a server is for or which service is used, and CrayonKat has nothing to do with the companies behind them.

Net Fusion, the page that uses all your internet connections at once, runs on the engine of [net-merge](https://github.com/net-merge/net-merge) by Rohit Mahto. Thank you! It's MIT licensed too, and its driver is [Wintun](https://www.wintun.net) from the WireGuard project.

The route map gets its locations from [RIPE IPmap](https://ipmap.ripe.net) by RIPE NCC and from pings by [Globalping](https://globalping.io). [Team Cymru](https://www.team-cymru.com/ip-asn-mapping) says who runs a router. The outline of the world is from [Natural Earth](https://www.naturalearthdata.com), and the flags are [circle-flags](https://github.com/HatScripts/circle-flags) by HatScripts, MIT licensed.

The tunnel on the DNS page is [WireGuard](https://www.wireguard.com)'s own Go code, and [tailscale/wf](https://github.com/tailscale/wf) keeps the DNS in it. How to get an account for it was found out by [wgcf](https://github.com/ViRb3/wgcf). CrayonKat has nothing to do with Cloudflare.

CrayonKat is [MIT licensed](LICENSE). It's a solo project, so pull requests aren't accepted. The [development guide](docs/development.md) covers building, tests and the design notes.
