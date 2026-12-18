# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users
Two kinds of people, weighted equally:
- Developers and homelabbers who run CrayonKat on a Raspberry Pi, an old PC or a laptop to watch their own sites, APIs, ports and certificates. Comfortable with a terminal.
- Less technical owners (small teams, freelancers) who just want to know "is my site up?" and add sites in the browser.

They look at it in three ways: a quick glance on a phone, a browser tab left open on a laptop, and an always-on second screen or wall display.

## Product Purpose
CrayonKat checks websites and services on a schedule and shows whether each one is up, slow, or down, with its recent history. Success: one glance answers "is everything fine?", and when something breaks, the page says what broke, since when, and why (timeout, DNS, TLS, HTTP status...).

## Positioning
A single small Go binary that anyone can run on their own hardware, no account, no cloud, no database to set up. Light enough for a Pi with 1 GB of RAM (measured: ~18 MB RSS with 4 monitors, ~32 MB with 1,000 monitors). Failure reasons are classified (TIMEOUT, REFUSED, DNS, TLS, HTTP status, CERT_EXPIRING), not just "down". A hosted paid version may come later on the same tech.

## Operating Context
- The binary serves its own pages. The status page is read-only; the dashboard (add, edit, remove monitors) only works on the machine itself (localhost).
- Other devices view the status page over the LAN, or remotely through Tailscale or Cloudflare Tunnel.
- Check kinds: HTTP(S) URL, `tcp://host:port`, `dns://host`, `tls://host:port`.
- Statuses: UP (green), DEGRADED (slow, counts as up, yellow), DOWN (red), UNKNOWN (grey, left out of uptime, e.g. rate-limited or cancelled), and "waiting" before the first check.
- History today: the last 60 checks per monitor, in memory.
- Telegram alerts are planned next (DOWN after 2 failures in a row, RECOVERED on the first UP).

## Capabilities and Constraints
- Server-rendered Go `html/template` pages, embedded in the binary. No JS framework. Small amounts of plain JS only where they earn it.
- Must stay light on low-end devices: small pages, no web fonts required, CSS animations, SVG charts drawn on the server.
- Works with no JS for core reading (status page). Dashboard forms use POST-redirect-GET.
- Respect `prefers-color-scheme` (light and dark) and `prefers-reduced-motion`.
- Targets (URLs, hosts) are hidden on the public status page; only names show.
- Up to 10,000 monitors; realistic home use is 3 to 50.
- Undecided: response-time chart history length (needs storage, Phase 3), alert settings UI.

## Brand Commitments
- Name: CrayonKat. Tagline on the banner: "Probe. Verify. Stay up."
- Mascot: an original 8-bit pixel cat holding a crayon. White cat in light mode, black cat in dark mode. A small buddy present on every page (by the summary), bigger on first-run and empty screens. Its mood follows status: drawing when all up, alarmed when something is down, asleep while waiting, inviting on first run. Must be our own character, not Claude's or any other brand's mascot.
- Existing banner: `docs/assets/banner.png` (a cat drawing with a green crayon).
- Voice: plain, short, friendly, never cutesy in error states.

## Evidence on Hand
- Real measured numbers: load tests in the README "Performance" section and ADR 0001; memory numbers above.
- No users, testimonials, or uptime claims exist. Don't invent any.

## Product Principles
1. One glance answers "is everything fine?"
2. When something breaks, say what, since when, and why, in plain words.
3. Light enough to run anywhere; every byte on the page earns its place.
4. Your data stays on your machine: no account, no cloud.
5. Friendly, but the cat never gets in the way of the answer.

## Accessibility & Inclusion
Status is never shown by color alone (always a word or shape too). WCAG AA contrast in both themes. Animations stop under `prefers-reduced-motion`.
