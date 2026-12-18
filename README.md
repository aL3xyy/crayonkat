# CrayonKat

[![CI](https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml/badge.svg)](https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml)

![CrayonKat: a cat drawing with a green crayon, next to the tagline "Probe. Verify. Stay up."](docs/assets/banner.png)

Uptime monitoring written in Go. Planned: probes in several regions that vote before calling a site DOWN, and a highly available control plane.

> 🚧 **Early development.** Phase 1 is done: the probe that checks whether a site is up. Phase 2 is done: a scheduler that runs thousands of those checks on time. On top of that there's a status page, a details page per monitor and a browser dashboard to add and edit monitors. Alerts are next. In a load test with 200 workers it ran 10,000 checks every 30 seconds with a p99 start delay of about 1ms; at the default 100 workers the same load fell behind ([results](#performance)).

## Progress

| Phase | What | Status |
|---|---|---|
| 0. Design | Requirements, check rules, alerting policy ([doc](docs/design/000-requirements.md)) | ✅ Done |
| 1. Networking | `probe check` CLI: HTTP, TCP, DNS and TLS checks with classified failures ([doc](docs/design/001-probe.md)) | ✅ Done |
| 2. Concurrency | Scheduler and worker pool that run thousands of checks on time, load-tested ([doc](docs/design/002-scheduler.md)) | ✅ Done |
| UI | Status page, details page per monitor and a dashboard to add and edit monitors ([doc](docs/design/004-dashboard.md), [doc](docs/design/005-ui.md)) | ✅ Done |
| Alerts | Telegram, email and webhook alerts ([doc](docs/design/003-status-and-alerts.md)) | ⏳ Next |
| 3+ | Storage, multi-region probes, high availability | ⏳ Planned |

## Why

A monitoring script on one machine isn't reliable. If the machine sleeps, crashes or loses internet, monitoring stops, and a brief network blip can look like an outage. The plan is for CrayonKat to run probes from several regions and declare a site **DOWN** only when most of them agree, so one probe's bad network can't trigger a false alert.

## What works today

The `probe check` command checks one target and reports the result. A web URL gets an HTTP check, `tcp://host:port` checks that a port accepts connections, `dns://host` checks that a name still resolves, and `tls://host:port` checks the site's certificate:

```bash
go run ./cmd/probe check https://example.com
# UP - 200 https://example.com 422ms

go run ./cmd/probe check http://does-not-exist.invalid
# DOWN DNS 0 http://does-not-exist.invalid 1ms

go run ./cmd/probe check tcp://example.com:443
# UP - 0 tcp://example.com:443 120ms

go run ./cmd/probe check dns://example.com
# UP - 0 dns://example.com 126ms

go run ./cmd/probe check tls://example.com:443
# UP - 0 tls://example.com:443 183ms expires=2027-02-22
```

Each line is: status, reason (`-` when UP), HTTP status code (`0` when there isn't one), target, latency. TLS checks add the certificate's expiry date at the end.

| Situation | Result | Exit code |
|---|---|---|
| Redirected to another site | `DOWN` with reason `UNEXPECTED_REDIRECT` | `2` |
| Status 200 to 399 in under 10s | `UP` | `0` |
| Status 200 to 399, but 10s or slower | `DEGRADED` with reason `SLOW` | `1` |
| Status 429 (rate limited) | `UNKNOWN` with reason `RATE_LIMITED` | `3` |
| Any other status (4xx, 5xx) | `DOWN` with reason `HTTP_STATUS` | `2` |
| No response | `DOWN` with a reason: `TIMEOUT` (15s), `REFUSED`, `RESET`, `DNS`, `TLS` or `OTHER` | `2` |
| Invalid target (no or unknown scheme, no host, bad port) | `UNKNOWN` | `3` |
| Check stopped (Ctrl+C) | `UNKNOWN` with reason `CANCELED` | `3` |
| Wrong arguments | usage message | `3` |

For `tcp://` targets it's simpler: a completed TCP handshake is `UP`, a failure is `DOWN` with the same reasons as an HTTP check that got no response (`TIMEOUT`, `REFUSED`, `RESET`, `DNS` or `OTHER`), and a missing port is `UNKNOWN`.

For `dns://` targets, a name that resolves to at least one address is `UP`, a lookup that fails is `DOWN` with `DNS` or `TIMEOUT`, and an empty name or an IP is `UNKNOWN`. It uses the machine's own resolver, so a cached answer can hide a fresh DNS outage for a while.

For `tls://` targets, a certificate that fails the handshake (expired, untrusted or for the wrong name) is `DOWN` with `TLS`. A valid one that expires within 14 days is `DEGRADED` with `CERT_EXPIRING` (exit code `1`), so there's time to renew it. Anything else is `UP`. Certificates are trusted the same way a browser trusts them, through the system's certificate authorities. A missing port is `UNKNOWN`.

`https://` checks read the same certificate from the answer they already got, so an otherwise `UP` site with a certificate expiring within 14 days is also `DEGRADED` with `CERT_EXPIRING`, and the line ends with `expires=`.

`REFUSED` means nothing is listening on the port. `RESET` means the server, or a firewall or proxy in between, cut the connection off mid-way.

Exit codes follow the Nagios convention (`0` OK, `1` warning, `2` critical, `3` unknown), so other monitoring tools can read them.

The result goes to stdout and error details to stderr, so you can script it:

```bash
go run ./cmd/probe check https://example.com || echo "site is not up"
```

To build a binary instead of using `go run`:

```bash
go build -o bin/probe ./cmd/probe
./bin/probe check tls://example.com:443
```

## Running it continuously

`crayonkat` is the long-running program. It reads a list of monitors and checks each one on its own interval with a fixed pool of workers. Start it:

```bash
go run ./cmd/crayonkat
```

Then open the **dashboard** at <http://127.0.0.1:8080/admin> and add your sites: a website, a port, a domain or a certificate. Every change is saved to `monitors.json` and applied right away, no restart needed. The file is written safely (a temporary file, flushed to disk, then renamed over the old one), so a crash or a pulled plug never leaves half a file. Without a `monitors.json` it starts with an empty list; the startup log prints the full path it saves to.

You can also write the file by hand, or start from the example with `cp monitors.example.json monitors.json`. Don't do both while it runs: the next dashboard save overwrites hand edits.

```json
[
  {"name": "example site", "target": "https://example.com", "interval": "30s"},
  {"name": "example dns", "target": "dns://example.com"}
]
```

The interval defaults to 1 minute and can't be under 10 seconds. Targets use the same formats as `probe check`. Up to 10,000 monitors. The file is checked at startup: an unknown scheme (only lowercase `http`, `https`, `tcp`, `dns` and `tls`), a missing host or port, or two monitors with the same name stops it with an error instead of turning into a false DOWN later. It logs one line per check, and once a minute a summary of how late checks started:

```
level=INFO msg=check name="example site" status=UP reason="" latency=608ms lateness=6.6ms
level=INFO msg=lateness count=6 skipped_late=0 skipped_overrun=0 p50=7.4ms p99=8.9ms max=8.9ms
```

It also serves a **status page** at <http://127.0.0.1:8080>. The headline says what matters first ("shop is down", "All 5 monitors up"), and each monitor gets a row with its status, a bar of its last 60 checks, the uptime % over them and its latency. Click a row to open its details: what went wrong and since when, the response (like `200 OK` or `Port open`), average and p95 response time, certificate expiry, the last outage and a response-time chart. There's a light, dark and system theme. The page refreshes itself every 30 seconds, but waits while a row is open. "Show all details" opens a page per monitor with its recent checks, min/max/avg/p95 response time and a larger chart. History lives in memory (the last 60 checks per monitor), so it starts empty after a restart.

Targets are never shown by default, only names, so the page is safe to share. `-show-links` adds a "Visit site" link for `http(s)` monitors (without any password or query string in the address); `tcp://`, `dns://` and `tls://` targets stay hidden even then.

Flags: `-monitors` (default `monitors.json`), `-workers` (default `100`), `-show-links` (default off) and `-addr` (default `127.0.0.1:8080`, so only this machine can open the page). Use `-addr :8080` to make the page reachable from other machines, which is also what a Docker container needs, since a port mapping can't reach `127.0.0.1` inside it. The startup log then lists the machine's network addresses, like `http://192.168.1.20:8080`, to open from a phone on the same WiFi.

**The dashboard only works on the machine CrayonKat runs on**, because there's no login yet. It's turned off with `-addr :8080`, and then monitors are edited in the file. Even on localhost, requests that name another host (DNS rebinding), requests marked by a proxy or tunnel, and forms posted from other websites (cross-site request forgery) are refused. Don't point a reverse proxy or tunnel at the default `127.0.0.1:8080`: use `-addr :8080` for that, which turns the dashboard off.

**Seeing it from anywhere:** [Tailscale](https://tailscale.com) puts your phone and the machine on one private network, so `http://<machine>:8080` works from anywhere without opening a port. [Cloudflare Tunnel](https://www.cloudflare.com/products/tunnel/) gives the status page a public link. Either way, run with `-addr :8080` so the page is reachable, and think before adding `-show-links` to a public page. Ctrl+C or `SIGTERM` stops it: no new checks start, running ones get 5 seconds to finish before they're cancelled, and the page stops at the same time.

## Screenshots

All in dark mode, taken from a real run: five public targets, plus a local test server that was stopped halfway through so one monitor goes down.

**Status page.** The headline names what's broken, and each row shows its last 60 checks, uptime and latency.

![Status page: six monitors, five up and "local api" down, each with a bar of its last 60 checks, uptime and latency](docs/assets/screens/status.png)

**A row opened.** What went wrong and since when, the response, average and p95 response time, certificate expiry and a small response-time chart.

![The "local api" row opened: connection refused, down since 22:27, and a chart where the line stops and a red "no response" band starts](docs/assets/screens/status-details-down.png)
![The "github" row opened: 200 OK, 774 ms average, certificate expiring 27 Jan 2027, and a green response-time chart](docs/assets/screens/status-details-up.png)

**Full details** ("Show all details"). Summary numbers, the last 60 checks, a larger response-time chart with avg, min, max and p95, every recent check, the certificate and the check settings.

<table>
<tr>
<td><img src="docs/assets/screens/detail-down.png" alt="Details page for a monitor that is down: uptime 59.3%, the outage in the chart, and recent checks turning from Up to Down"></td>
<td><img src="docs/assets/screens/detail-up.png" alt="Details page for github: 100% uptime, 888 ms average, the certificate expiry and recent checks"></td>
</tr>
</table>

**Dashboard.** Add, edit and remove monitors from the browser. Changes are saved to `monitors.json` and apply right away.

![Dashboard listing the six monitors with their target, interval, status and an Edit button](docs/assets/screens/admin.png)

<table>
<tr>
<td><img src="docs/assets/screens/admin-edit.png" alt="Edit form for local api with name, type, address and interval, and a Remove monitor section"></td>
<td><img src="docs/assets/screens/admin-new-error.png" alt="Add monitor form showing the error 'already used by another monitor' under the name field"></td>
</tr>
</table>

**First start.** With no monitors yet, the dashboard points you to adding one.

![Empty dashboard: the pixel cat, "Nothing to watch yet" and an "Add your first monitor" button](docs/assets/screens/admin-empty.png)

## Performance

The number that matters for a scheduler is **lateness**: how long after its planned time a check actually starts. A check that starts late means an alert that arrives late. It's measured from the planned time, so time spent waiting for a free worker counts too.

Load test on 2026-12-16, every monitor an HTTP check at a 30s interval, 10 minutes per run:

| Monitors | Workers | Checks per minute (planned) | Skipped per minute | p50 | p99 | Max |
|---|---|---|---|---|---|---|
| 100 | 100 | 200 (200) | — | 0.6ms | 1.1ms | ~1.5ms |
| 1,000 | 100 | 2,000 (2,000) | — | 0.6ms | 1.1ms | ~2ms |
| 5,000 | 100 | 10,000 (10,000) | — | 0.56ms | 45ms | 94ms |
| 10,000 | 100 | ~11,900 (20,000) | ~8,000 (6,700–9,800) | 30–37s | 48s | 49s |
| 10,000 | 200 | 20,000 (20,000) | — | 0.49ms | 1.07ms | 32ms |

— means the run happened before skip counting existed; checks per minute matched the plan, so nothing was being skipped. The 10,000 / 100 skip count is from a rerun on 2026-12-17. It's the total only: that run's split into late and overrun came from a version that miscounted some late starts as overruns (fixed since).

Every one of the ~442,000 checks came back `UP`.

What the numbers show:

- **The worker pool sets the ceiling.** Each check took 500ms, so 100 workers can finish at most 100 / 0.5s = 200 checks a second, or 12,000 a minute (Little's Law). At 10,000 monitors, which need 20,000 a minute, it topped out at ~11,900.
- **Overload degrades gracefully.** When it fell behind, lateness leveled off at ~48s instead of growing forever, because a monitor that misses its slot skips to the next one instead of piling up a backlog. Monitors were checked about every 50s instead of every 30s, and nothing crashed. The skipped runs are the real cost: about 8,000 a minute, which matches 20,000 planned minus ~11,900 run. The lateness numbers only cover checks that ran, which is why the summary line also reports skipped runs, split in two: `skipped_late` means the pool started a check a whole interval late, so it needs more workers; `skipped_overrun` means a check itself ran past its next slot, which is a slow or dead target, not a scheduler problem.
- **Doubling the pool fixed it.** With 200 workers, 10,000 monitors ran on schedule with a p99 of ~1ms.

The test setup and its limits:

- One laptop (Ryzen 5 5600H, Ubuntu), with the scheduler and the test server on the same machine over loopback, so they shared the CPU and there was no real network in between.
- The test server answered every request with `200` after exactly 500ms. Real sites vary, and slower ones need more workers for the same load.

To run it yourself, start the test server in one terminal and the scheduler in another:

```bash
go build -o bin/ ./cmd/...
bin/fakeserver                          # answers every request after 500ms
bin/genmonitors -n 5000 -o load5000.json
bin/crayonkat -monitors load5000.json > run.log
grep 'msg=lateness' run.log             # one summary per minute
```

## Tests

```bash
go test -race ./...
```

The tests don't need internet. They start real servers on `127.0.0.1` and cause each failure on purpose: a closed port for `REFUSED`, a reserved `.invalid` name for `DNS`, an untrusted self-signed cert for `TLS`, a connection closed with RST for `RESET`, and so on. They're table-driven and run with the race detector.

## Coming next

- Alerts by Telegram, email and webhook
- A database for longer history (24 h, 7 d and 30 d uptime) and incidents
- A live demo deployment
- Scheduler metrics with OpenTelemetry
- Probes in 3 regions with a majority vote

## Requirements

- Go 1.26+

## Docs

- [Requirements](docs/design/000-requirements.md): what CrayonKat must do and why
- [Probe design](docs/design/001-probe.md): how `probe check` works, the decisions behind it, and its known limits
- [Scheduler design](docs/design/002-scheduler.md): how checks are timed and spread across workers, and how lateness is measured
- [Status page and alerts design](docs/design/003-status-and-alerts.md): the results store, the status page, and how alerts will work
- [Dashboard design](docs/design/004-dashboard.md): adding and editing monitors in the browser, live changes to the scheduler, and the localhost-only security rules
- [UI design](docs/design/005-ui.md): the status page, its details, the theme switch and the cat
- [ADR 0001: worker pool size](docs/adr/0001-worker-pool-size.md): why the pool is fixed at 100 workers by default, with the measured limits

## License

MIT, see [LICENSE](LICENSE).
