# 012 — Traffic through Cloudflare

Status: Built · Windows only

## Problem

Encrypted DNS hides the lookups, but a provider still sees which addresses someone connects to. Cloudflare's WARP app fixes that for free, and people asked for its modes here without a second program.

## Scope

**In:** the WARP app's modes with the same names. All traffic with three kinds of DNS, traffic without the DNS, and a local proxy.

**Out:**

- **Choosing a country.** WARP always uses the nearest one.
- **Blocking everything when the tunnel fails.** It would leave people without internet and without knowing why.
- **MASQUE,** the newer way that looks like normal web traffic. It gets through networks that block WireGuard, but there's no library for it that promises to stay the same.
- **Staying on without CrayonKat.** That needs a service in the background with admin rights.

## Is it allowed?

Checked on 2026-12-23. Cloudflare's terms are about its own app and don't mention other programs, neither for nor against. They do say that Cloudflare may limit or block any kind of use. So:

- CrayonKat calls itself CrayonKat there and doesn't pretend to be the app. It got an account that way.
- People agree to the terms themselves, before anything is sent.
- The page says that Cloudflare can stop this at any time. If it does, turning it on fails and nothing else breaks.

## How it works

1. **An account.** CrayonKat makes a WireGuard key and sends the public half to Cloudflare, which answers with its own key and two addresses. It's saved and used again.
2. **The tunnel** is WireGuard's Go code, inside a second copy of CrayonKat with admin rights, like [Net Fusion's](009-net-fusion.md). Both start and talk the same way (`internal/elevate`).
3. **First the connection, then the routes.** The helper tries Cloudflare's four ports for 3 seconds each, twice, because now and then a try gets no answer. Only after an answer does it touch Windows.
4. **Routes.** Two halves, `0.0.0.0/1` and `128.0.0.0/1`, win over the normal route without replacing it. The home network has closer routes and stays reachable. The tunnel's own packets are tied to the real adapter, or they would go into the tunnel again. Windows' own routes on the tunnel's adapter are deleted, or a search for a printer at home would go into the tunnel. Only the one to the tunnel's address stays: the small DNS server below is only reached over that.
5. **A last look.** CrayonKat opens a page of Cloudflare's that says if the visit came through WARP. If it doesn't, everything is turned off again.

Changing between the four modes for the whole PC only changes the DNS, so Windows doesn't ask again.

## DNS

Windows asks the DNS servers of every adapter at once. The router's would still see each name, next to the tunnel. A rule in the Windows firewall blocks port 53 outside the tunnel. It belongs to a session that Windows ends with the program, also after a crash.

- **UDP:** the tunnel's adapter gets 1.1.1.1.
- **TLS and HTTPS:** a small DNS server in the helper listens on the tunnel's own address and passes every question on, encrypted. Windows could do it itself, but keeps TLS in a list for the whole PC, and a crash would leave that behind.
- **Traffic only:** no rule and no server, Windows goes on asking what it had.

## Local proxy

SOCKS5 and HTTP on `127.0.0.1:40000`, the WARP app's port. The whole tunnel runs inside CrayonKat with a network stack of its own, so there's no adapter, no route and no admin rights.

## What it costs

- All traffic passes through one more program. How that feels in a game has to be measured before a release.
- WireGuard is UDP. A network that blocks it blocks all of this.
