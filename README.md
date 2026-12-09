# CrayonKat

<img width="1402" height="1122" alt="Kawaii Cat Hugging a Giant Crayon" src="https://github.com/user-attachments/assets/6e779c19-f6d6-46e1-86b2-894e04d030db" />

Multi-region uptime and incident monitoring with a highly available control plane, written in Go.

> 🚧 **Early development.** Phase 1 (networking) is in progress: the probe that checks whether a site is up.

## Progress

| Phase | What | Status |
|---|---|---|
| 0. Design | Requirements, check rules, alerting policy ([doc](docs/design/000-requirements.md)) | ✅ Done |
| 1. Networking | `probe check` CLI: HTTP checks with timeouts, then TCP/DNS/TLS | 🔨 In progress |
| 2. Control plane | API and PostgreSQL storage for monitors and results | ⏳ Planned |
| 3+ | Shipping, multi-region probes, high availability | ⏳ Planned |

## Why

A monitoring script on one machine isn't reliable. If the machine sleeps, crashes or loses internet, monitoring stops, and a brief network blip can look like an outage. CrayonKat runs probes from several regions and declares a site **DOWN** only when most of them agree, so one probe's bad network can't trigger a false alert.

## What works today

The `probe check` command checks one target and reports the result. A web URL gets an HTTP check, `tcp://host:port` checks that a port accepts connections, and `dns://host` checks that a name still resolves:

```bash
go run ./cmd/probe check https://example.com
# UP - 200 https://example.com 422ms

go run ./cmd/probe check http://does-not-exist.invalid
# DOWN DNS 0 http://does-not-exist.invalid 1ms

go run ./cmd/probe check tcp://example.com:443
# UP - 0 tcp://example.com:443 120ms

go run ./cmd/probe check dns://example.com
# UP - 0 dns://example.com 126ms
```

Each line is: status, reason (`-` when UP), HTTP status code (`0` when there isn't one), target, latency.

| Situation | Result | Exit code |
|---|---|---|
| Redirected to another site | `DOWN` with reason `UNEXPECTED_REDIRECT` | `2` |
| Status 200 to 399 in under 10s | `UP` | `0` |
| Status 200 to 399, but 10s or slower | `DEGRADED` with reason `SLOW` | `1` |
| Status 429 (rate limited) | `UNKNOWN` with reason `RATE_LIMITED` | `3` |
| Any other status (4xx, 5xx) | `DOWN` with reason `HTTP_STATUS` | `2` |
| No response | `DOWN` with a reason: `TIMEOUT` (15s), `REFUSED`, `DNS`, `TLS` or `OTHER` | `2` |
| Invalid URL | `UNKNOWN` | `3` |
| Wrong arguments | usage message | `3` |

For `tcp://` targets it's simpler: a completed TCP handshake is `UP`, a failure is `DOWN` with `TIMEOUT`, `REFUSED` or `DNS`, and a missing port is `UNKNOWN`.

For `dns://` targets, a name that resolves to at least one address is `UP`, a lookup that fails is `DOWN` with `DNS` or `TIMEOUT`, and an empty name or an IP is `UNKNOWN`. It uses the machine's own resolver, so a cached answer can hide a fresh DNS outage for a while.

Exit codes follow the Nagios convention (`0` OK, `1` warning, `2` critical, `3` unknown), so other monitoring tools can read them.

The result goes to stdout and error details to stderr, so you can script it:

```bash
go run ./cmd/probe check https://example.com || echo "site is not up"
```

## Coming next

- TLS certificate expiry checks
- A control plane that stores results in PostgreSQL and opens incidents
- Probes in 3 regions with a majority vote
- Alerts by Telegram and email

## Requirements

- Go 1.26+

## Docs

- [Requirements](docs/design/000-requirements.md): what CrayonKat must do and why
- [Architecture decisions](docs/adr/): records of key design choices
