# CrayonKat

[![CI](https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml/badge.svg)](https://github.com/aL3xyy/crayonkat/actions/workflows/ci.yml)

![CrayonKat: a cat drawing with a green crayon, next to the tagline "Probe. Verify. Stay up."](docs/assets/banner.png)

Multi-region uptime and incident monitoring with a highly available control plane, written in Go.

> 🚧 **Early development.** Phase 1 is done: the probe that checks whether a site is up. Phase 2, a scheduler that runs checks on a timer, is next.

## Progress

| Phase | What | Status |
|---|---|---|
| 0. Design | Requirements, check rules, alerting policy ([doc](docs/design/000-requirements.md)) | ✅ Done |
| 1. Networking | `probe check` CLI: HTTP, TCP, DNS and TLS checks with classified failures ([doc](docs/design/001-probe.md)) | ✅ Done |
| 2. Concurrency | Scheduler and worker pool that run thousands of checks on time | 🔜 Next |
| 3+ | Storage and API, alerts, multi-region probes, high availability | ⏳ Planned |

## Why

A monitoring script on one machine isn't reliable. If the machine sleeps, crashes or loses internet, monitoring stops, and a brief network blip can look like an outage. CrayonKat runs probes from several regions and declares a site **DOWN** only when most of them agree, so one probe's bad network can't trigger a false alert.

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
| Invalid URL | `UNKNOWN` | `3` |
| Check stopped (Ctrl+C) | `UNKNOWN` with reason `CANCELED` | `3` |
| Wrong arguments | usage message | `3` |

For `tcp://` targets it's simpler: a completed TCP handshake is `UP`, a failure is `DOWN` with `TIMEOUT`, `REFUSED` or `DNS`, and a missing port is `UNKNOWN`.

For `dns://` targets, a name that resolves to at least one address is `UP`, a lookup that fails is `DOWN` with `DNS` or `TIMEOUT`, and an empty name or an IP is `UNKNOWN`. It uses the machine's own resolver, so a cached answer can hide a fresh DNS outage for a while.

For `tls://` targets, a certificate that fails the handshake (expired, untrusted or for the wrong name) is `DOWN` with `TLS`. A valid one that expires within 14 days is `DEGRADED` with `CERT_EXPIRING` (exit code `1`), so there's time to renew it. Anything else is `UP`. Certificates are trusted the same way a browser trusts them, through the system's certificate authorities. A missing port is `UNKNOWN`.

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

## Tests

```bash
go test -race ./...
```

The tests don't need internet. They start real servers on `127.0.0.1` and cause each failure on purpose: a closed port for `REFUSED`, a reserved `.invalid` name for `DNS`, an untrusted self-signed cert for `TLS`, a connection closed with RST for `RESET`, and so on. They're table-driven and run with the race detector.

## Coming next

- A scheduler that runs many checks on a timer, with a bounded worker pool
- A control plane that stores results in PostgreSQL and opens incidents
- Probes in 3 regions with a majority vote
- Alerts by Telegram and email

## Requirements

- Go 1.26+

## Docs

- [Requirements](docs/design/000-requirements.md): what CrayonKat must do and why
- [Probe design](docs/design/001-probe.md): how `probe check` works, the decisions behind it, and its known limits

## License

MIT, see [LICENSE](LICENSE).
