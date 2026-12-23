# 000 — Requirements

Status: Written in Phase 0, brought up to date 2026-12-20 · what changed is listed below

## What changed since the first draft

- **SQLite instead of Postgres** ([ADR 0002](../adr/0002-sqlite-for-history.md)). CrayonKat is one program on one machine, and a file next to it needs nothing extra installed or running.
- **A web UI is in.** A dashboard adds monitors and sets up alerts, and a status page shows them. Friends without a terminal couldn't use CrayonKat otherwise.
- **Download and run instead of `docker compose up`.** One file per system, a double-click on Windows ([design note 007](007-releases-and-updates.md)). Servers can use the Dockerfile and `compose.yaml`.
- **Alerts on Discord, Slack, Telegram, ntfy or a webhook.** Discord was easier to set up for friends. Email isn't built yet.
- **DOWN and certificates that run out send a message.** A slow site (DEGRADED) only shows on the pages.
- **Checks every minute by default**, not every 5. A check is cheap, and 5 minutes made an outage take 10 to alert.
- **A monitor can look for a text on the page**, next to the expected status code. Some broken sites answer with a 200.
- **Multi-region hasn't started** (Phase 4).

## Problem

CrayonKat is something I'm building for me and my friends to keep an eye on our websites and APIs and know when they go down. A simple script running on one machine isn't always reliable because it might stop working if the machine crashes, goes to sleep, or loses internet. It can also mistake temporary network issues for actual outages, leading to unnecessary alerts or missed problems.

## Users

- **Me:** I monitor my personal portfolio and side projects.
- **Friends:** they run their **own copy** (self-hosted). There are no shared accounts, and their data never touches my system.
- I'm usually away from my PC, so alerts must reach my **phone**.

## Deployment modes

| Mode | Who | How |
|---|---|---|
| **Single-node** | Friends, anyone who downloads it | Download one file and run it; everything else is set up in the dashboard |
| **Multi-region HA** | My own deployment | 3 regions, control plane with no single point of failure |

Single-node gets built first. Multi-region builds on top of it.

## What gets monitored

- My portfolio website
- Friends' personal projects (real URLs are needed for testing)
- HTTP(S) endpoints in v1

### Check rules

| Situation | Result |
|---|---|
| Response in under 10s with an expected status | **UP** |
| Response in 10–15s | **DEGRADED** |
| No response within 15s (total timeout) | **DOWN**, reason `TIMEOUT` |
| DNS failure, connection refused | **DOWN** |
| HTTP 5xx | **DOWN** |
| HTTP 4xx | **DOWN** by default; a monitor can expect one code instead (e.g. `401` for an auth-protected API) |
| HTTP 429 | **UNKNOWN**, reason `RATE_LIMITED`. The server responded, so it's alive; it is rejecting *our monitor*. |
| Redirects | Follow them (max 10, Go's default). If the final host isn't the same domain → **DOWN**, reason `UNEXPECTED_REDIRECT` |

### Multi-region verdict (majority vote)

| Regional results | Overall |
|---|---|
| 3 UP / 2 UP + 1 DOWN | **UP** |
| 2 DOWN + 1 UP / 3 DOWN | **DOWN** |
| Probe stops reporting | That region counts as **UNKNOWN**, not DOWN |
| Not enough reports for a majority | **UNKNOWN** |

Why a majority: the probes sit in different networks, so their failures are independent. If the site is really down, every probe sees it. If only one does, the problem is most likely near that probe.

Regional failures stay visible on their own, even when the overall status is UP.

**Principle:** never confuse the target failing with our monitoring failing. Silence from a probe tells us about the probe, not the target.

## Alerting

- **Discord, Slack, Telegram, ntfy or a webhook** (all free, a simple HTTPS API, no approval process, only some Slack workspaces need an admin to say yes). One channel at a time.
- **Email** as a second, independent channel, so alerts still arrive if the first is down *(planned)*
- **Check interval:** 1 min by default, configurable per monitor (10 s at the shortest)
- **Confirm before alerting:** 2 failures in a row → about 1–2 min from an outage to the alert
- **Notify on state transitions only**, not on every check
- DOWN → a message, and another when it's back · DEGRADED → shown on the page *(a warning message is planned)*

### SSL certificate expiry

- Warn at **14, 7, 3, 1** days before expiry
- Store the last warning in the SQLite history, per site and expiry date. That gives no duplicate alerts, and a renewed certificate has a new date, so its schedule starts fresh. The first plan used the certificate's fingerprint, but the date is already in every check and tells the same ([003](003-status-and-alerts.md#certificates)).

## Non-goals (v1)

- User accounts, logins, hosting other people's data
- WhatsApp (needs Meta business verification, templates and per-message cost)
- Configurable redirect allowlists (the same-domain rule is enough for v1)
- Non-HTTP checks in the multi-region verdict (TCP/DNS/TLS come in Phase 1 as probe primitives only)

## Open questions

- How do regions vote when some say **DEGRADED** (e.g. 1 UP, 1 DEGRADED, 1 DOWN)?
- Who gets alerted when a monitor stays **UNKNOWN** for a long time? Silent blindness is dangerous.
- How do we stop **flapping** (a site toggling UP/DOWN and spamming alerts)? Look into hysteresis.
- Where does my multi-region deployment run? → Decide in **Phase 4** (ADR).
- Should the database support many separate users (multi-tenant), or just one, since every friend runs their own copy? → Decide in **Phase 3**.
