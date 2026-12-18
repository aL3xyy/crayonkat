# CrayonKat

[![CI](https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml/badge.svg)](https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml)

![CrayonKat: a cat drawing with a green crayon, next to the tagline "Probe. Verify. Stay up."](docs/assets/banner.png)

**A self-hosted uptime monitor that's easy to run.** Start one program, open your browser and add your sites. CrayonKat watches them and shows what's up, what's down and why.

![Status page: six monitors, five up and "local api" down, each with a bar of its last 60 checks, uptime and latency](docs/assets/screens/status.png)

## Why CrayonKat

- **One program, nothing else.** No database, no Docker, no account. Runs on a laptop, an old PC or a Raspberry Pi.
- **Set up in the browser.** Add, edit and remove sites from the dashboard. Changes apply right away, no restart.
- **Tells you why, not just "down".** Timeout, connection refused, DNS failure, bad certificate or an HTTP error code.
- **Checks more than websites.** Websites, open ports, domain names and certificates that are about to expire.
- **A status page you can share.** Uptime bars, response-time charts, light and dark theme. Only names are shown, never addresses.
- **Keeps up.** Check every 10 seconds or once a day. In a load test it kept 10,000 sites on schedule ([numbers](docs/development.md#performance)).

## Get started

Prebuilt downloads are coming. For now, build it (needs [Go](https://go.dev/dl/) 1.26+):

```bash
git clone https://github.com/aL3xyy/crayonkat
cd crayonkat
go build -o crayonkat ./cmd/crayonkat
./crayonkat
```

Open <http://127.0.0.1:8080/admin> and add your first site. The status page is at <http://127.0.0.1:8080>.

To open the status page from your phone, run `./crayonkat -addr :8080` and use the address it prints. See the [usage guide](docs/usage.md) for everything else.

## A closer look

<table>
<tr>
<td><img src="docs/assets/screens/status-details-down.png" alt="A row opened: connection refused, down since 22:27, and a response-time chart where the line stops"></td>
<td><img src="docs/assets/screens/detail-up.png" alt="Details page for github: 100% uptime, 888 ms average, the certificate expiry and recent checks"></td>
</tr>
<tr>
<td><img src="docs/assets/screens/admin.png" alt="Dashboard listing six monitors with their target, interval, status and an Edit button"></td>
<td><img src="docs/assets/screens/admin-empty.png" alt="Empty dashboard: the pixel cat, 'Nothing to watch yet' and an 'Add your first monitor' button"></td>
</tr>
</table>

## Status

Early, but it works today: monitoring, the status page and the dashboard. History is kept in memory (the last 60 checks per site), so it resets on restart.

Coming next:

- Alerts by Telegram, email and webhook
- Longer history (24 h, 7 d and 30 d uptime) and incidents
- Prebuilt downloads

## Learn more

- [Usage guide](docs/usage.md): the dashboard, flags, reaching it from other devices, and the `probe check` command
- [Development](docs/development.md): tests, the load test and the design notes

## License

MIT, see [LICENSE](LICENSE).
