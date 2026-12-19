<h1 align="center">CrayonKat</h1>

<p align="center"><b>Uptime monitoring you can run anywhere.</b></p>

<p align="center">
  <a href="https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml"><img src="https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-green" alt="MIT license"></a>
</p>

<p align="center">
  <img src="docs/assets/screens/status.png" width="900" alt="CrayonKat status page: six monitors, five up and one down, each with a bar of its last 60 checks, uptime and latency">
</p>

CrayonKat is an open-source, self-hosted uptime monitor. Run one program on a laptop, an old PC or a Raspberry Pi, add your sites from the browser, and get a status page that shows what's up, what's down and why.

### What can you monitor?

#### Websites

Checks that a site answers, how fast, and with which status code. A slow answer shows as degraded, a redirect to another site as down.

#### Ports

Checks that a server accepts connections on a port, like a database or a game server.

#### Domain names

Checks that a domain still resolves, so an expired domain or broken DNS is caught early.

#### Certificates

Shows a warning on the page 14 days before a certificate expires, and flags ones that are expired, untrusted or for the wrong name. Alerts for expiring certificates are coming next.

### What you get

#### A status page you can share

Uptime bars for the last 60 checks, response times and a clear headline that names what's broken. Only names are shown, never addresses.

<p align="center">
  <img src="docs/assets/screens/status-details-down.png" width="900" alt="A row opened: connection refused, down since 14:05, and a response-time chart where the line stops">
</p>

#### Alerts on Discord and Telegram

A message when a site goes down, with the reason, and one when it's back. A single failed check doesn't wake you up, and many sites going down at once is one message. If your own internet drops, CrayonKat notices and doesn't blame the sites ([how](docs/usage.md#no-internet)). You set alerts up in the dashboard ([how](docs/usage.md#alerts)).

#### A history that survives restarts

Uptime over 24 hours, 7 days and 30 days, every outage with its length and reason, and a 24-hour response-time chart. It's all in one file next to your settings.

#### A dashboard to manage your sites

Add, edit and remove sites from the browser. Changes apply right away, no restart.

<p align="center">
  <img src="docs/assets/screens/admin.png" width="900" alt="Dashboard listing six monitors with their target, interval, status and an Edit button">
</p>

### Why CrayonKat

1. **One program, nothing else.** No database to set up, no Docker, no account to create.
2. **Light.** About 18 MB of memory with 4 sites, about 37 MB with 1,000.
3. **Tells you why, not just "down".** Timeout, connection refused, DNS failure, bad certificate or an HTTP error code.
4. **Keeps up.** Check every 10 seconds or once a day. In a load test it kept 10,000 sites on schedule ([numbers](docs/development.md#performance)).

### Getting started

Download the file for your system from the [newest release](https://github.com/aL3xyy/crayonkat/releases/latest): Windows, macOS or Linux, on x86-64 or ARM64.

- **Windows:** double-click `crayonkat-windows-amd64.exe`. Windows may warn that it doesn't know the program, because it isn't signed with a paid certificate. Click **More info**, then **Run anyway**. The dashboard opens in your browser.
- **macOS:** in a terminal, `chmod +x crayonkat-darwin-arm64`, then `./crayonkat-darwin-arm64`. If macOS blocks it, allow it under **System Settings → Privacy & Security**. Use `darwin-amd64` on an Intel Mac.
- **Linux:** `chmod +x crayonkat-linux-amd64`, then `./crayonkat-linux-amd64`. Use `linux-arm64` on a Raspberry Pi with a 64-bit system.

Open <http://127.0.0.1:8080/admin> and add your first site. The status page is at <http://127.0.0.1:8080>. When a newer version is out, the dashboard says so and links to it ([what that sends](docs/usage.md#updates)).

Or build it yourself (needs [Go](https://go.dev/dl/) 1.26+):

```bash
git clone https://github.com/aL3xyy/crayonkat
cd crayonkat
go build -o crayonkat ./cmd/crayonkat
./crayonkat
```

**[Usage guide](docs/usage.md)** · **[Open it from your phone](docs/usage.md#running-crayonkat)**

### What's next

CrayonKat is early, but it works today. Coming next:

- Alerts by email and webhook
- Installing a new version from the dashboard with one click

## License

CrayonKat is [MIT licensed](LICENSE). It's a solo project, so pull requests aren't accepted. The [development guide](docs/development.md) covers building, tests and the design notes.
