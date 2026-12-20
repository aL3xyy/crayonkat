# 001 — Probe (`probe check`)

Status: Done · Phase 1 · written after the code

## Problem

The probe answers one question: is this target working right now, and if not, why? A target can be a website (HTTP), a port (TCP), a domain name (DNS) or a certificate (TLS).

"DOWN" alone isn't enough to fix anything. If the site breaks at 3am, the first thing to know is where to look: is the server off, is DNS broken, did the certificate expire? So every failed check comes with a reason that narrows it down.

The probe is the building block for the rest of CrayonKat. Later, a scheduler runs it on a timer from 3 regions, and the control plane takes a majority vote over the results (see [000-requirements](000-requirements.md)).

## Scope

**In:**

- Four kinds of target: HTTP(S) URLs, `tcp://host:port`, `dns://host` and `tls://host:port`.
- One target, checked once, from the command line.
- It gives back a status, a reason when not UP, the HTTP status code, the latency, the certificate expiry for TLS, and an exit code.

**Out, for now:**

- Running checks on a schedule
- Probes in several regions and the majority vote
- Alerts
- A config file with a list of monitors
- Certificate revocation checks
- Choosing which DNS server to ask

## How it works

One run of `probe check <target>`:

1. `main` hands the arguments to `run`, which checks them and sets up Ctrl+C handling and a 15s deadline.
2. `check` looks at the scheme (`tcp://`, `dns://`, `tls://`, anything else is HTTP) and calls the matching function: `CheckTCP`, `CheckDNS`, `CheckTLS` or `Check`.
3. That function talks to the target and returns a `Result`: status, reason, status code, latency, and the cert expiry for TLS.
4. `run` prints the result as one line and exits with a code that matches the status.

All four kinds go through one command. It's easier to learn, every kind prints the same line format, and adding a new kind is one more `case` in `check`.

## Result

| Status | Meaning | Exit code |
|---|---|---|
| `UP` | Working | `0` |
| `DEGRADED` | Working, but needs attention (slow, or cert expiring soon) | `1` |
| `DOWN` | Not working | `2` |
| `UNKNOWN` | Can't tell (bad input, the probe got rate limited, or the check was stopped) | `3` |

The reason says why a check isn't UP. It's empty only for UP, because there's nothing to fix then. DEGRADED and UNKNOWN get a reason too, since they also need someone to look.

| Reason | Meaning |
|---|---|
| `TIMEOUT` | No answer within 15s |
| `REFUSED` | Nothing listening on the port |
| `RESET` | The connection was cut off mid-way (crash, firewall, proxy) |
| `DNS` | The name doesn't resolve |
| `TLS` | The certificate is invalid, expired or for another name |
| `HTTP_STATUS` | The server answered with an error code (4xx, 5xx) |
| `WRONG_STATUS` | A good answer, but not with the status code the monitor expects |
| `TEXT_MISSING` | A good answer, but the text the monitor looks for isn't on the page |
| `RATE_LIMITED` | The server sent 429: it's alive, but won't answer the probe right now |
| `SLOW` | A good answer that took 10s or more |
| `UNEXPECTED_REDIRECT` | Redirects ended up on another site |
| `CERT_EXPIRING` | The certificate is valid but runs out within 14 days |
| `CANCELED` | The check was stopped (Ctrl+C or a shutdown) before it finished |
| `OTHER` | Failed in a way that isn't classified yet |

Exit codes follow the Nagios convention, the standard most monitoring tools already understand, so they can run the probe and read its result without extra work.

The result line goes to stdout and error details go to stderr. A script reading stdout always gets the same clean columns, and the error text can still be shown or logged separately.

## Decisions

**One 15s deadline on the context for every kind.**
At first the 15s limit was `http.Client.Timeout`, which only covers HTTP. A `tcp://` check had no limit at all and could hang forever on a host that never answers. A deadline on the context reaches every kind of check, since they all take `ctx`.
*Alternative:* a separate timeout inside each check. That's more code, and the limits could drift apart.

**429 → UNKNOWN, not DOWN.**
A 429 means the server answered, so it's alive. It just won't serve the probe right now. Calling that DOWN would be a false alert, and calling it UP would claim something the probe never saw.
*Alternative:* DOWN (false alarms) or UP (hides that the site couldn't be checked).

**Redirects are compared by site, using the public suffix list.**
`example.com` redirecting to `www.example.com` is the same site and shouldn't be DOWN. Comparing exact hostnames would flag it. The list knows where a site's name starts, so `bbc.co.uk` is one site, and two different `*.github.io` pages are two different sites.
*Alternative:* exact hostnames (false DOWNs), or "the last two parts of the name" (breaks on `co.uk`).

**The rules live in pure functions: `fromResponse` and `fromCert`.**
They take plain values (status code, latency, expiry date, current time) and return a status and reason. That makes the edges easy to test exactly: 399 vs 400, 10s minus 1ms vs 10s, exactly 14 days left. Testing those through a real server would need one that waits exactly 10s or a cert that expires at an exact moment, which is slow and flaky.
*Alternative:* rules inside the check functions, tested only through real connections.

**An expected text is searched in pieces of 32 KB, up to 1 MB** (added 2026-12-20).
A hundred checks can run at once, so loading whole pages could take 100 MB of memory. Each round keeps the last few bytes, or a text split between two pieces would be missed. It stops at the first match, which also helps with pages that never end. Only a good answer is searched: an error code already says more. The latency stays the time to the headers, so adding a text doesn't make a site look slower.
*Alternative:* `io.ReadAll` with a limit (simpler, but the memory), or regular expressions (more power than a "is it really up" check needs, and easy to get wrong).

**DNS uses the system resolver.**
It's the same resolver HTTP, TCP and TLS checks use, so the DNS check sees what they see. The catch is caching: the OS keeps answers until they expire, so a fresh DNS outage can stay hidden for a while.
*Alternative:* asking a specific DNS server directly. That avoids the cache, but it's more code and can be added later if needed.

**TLS: a bad cert is DOWN, one expiring within 14 days is DEGRADED.**
An expired or untrusted cert makes browsers block the site with a warning, so for users it's down. Warning 14 days early gives time to renew, because an expired cert is an outage everyone could see coming.
*Alternative:* only checking validity (no early warning), or treating expired as DEGRADED (but users can't use the site).

**OS error codes live in `errno_other.go` and `errno_windows.go`.**
Linux and Windows use different numbers for the same error (refused: `ECONNREFUSED` vs `10061`, reset: `ECONNRESET` vs `10054`), and Go's `syscall` package doesn't export the Windows ones. Build tags pick the right file for each OS, and `fromError` just checks the constants.
*Alternative:* one file that picks the codes with `runtime.GOOS` at run time. It works, but mixes both systems in every check. Build tags are the usual Go way, and each file stays simple.

**A stopped check is UNKNOWN / CANCELED, not DOWN.**
When the check is cancelled (Ctrl+C, or later a scheduler shutting down), the probe stopped looking, and nothing was learned about the target. `fromError` checks for `context.Canceled` first and returns UNKNOWN. A deadline running out is different: that means the target was too slow, so it stays DOWN / TIMEOUT.
*Alternative:* treating every error as DOWN. Then every shutdown would record a false DOWN for each check in flight.

**HTTP checks send a `CrayonKat/0.1` User-Agent.**
Go's default, `Go-http-client/1.1`, is used by a lot of bots, so some sites behind Cloudflare or a firewall answer it with a 403. The probe would call a healthy site DOWN. The User-Agent names the tool doing the checking, not the site being checked, so it's the same for everyone. The link in it tells site owners what's visiting.
*Alternative:* Go's default (false DOWNs), or pretending to be a browser (dishonest, and firewalls catch it anyway).

**Standard library only, plus `golang.org/x/net/publicsuffix`.**
The probe is an HTTP *client*. Gin is a framework for writing HTTP *servers* (routing, middleware), so it has nothing to offer here. The public suffix list isn't in the standard library, but `x/net` is maintained by the Go team.
*Alternative:* a hand-written suffix list. The real one has thousands of entries and keeps changing, so a hand-written copy would be wrong.

## Testing

The tests never touch the internet. They start real servers on the machine itself (`127.0.0.1`) and make each failure happen on purpose:

| Case | How the test makes it happen |
|---|---|
| Normal answers (200, 404, 500, redirects) | `httptest.NewServer` with a handler that returns that answer |
| Timeout | A server slower than the client's limit, or a context whose deadline has already passed |
| Refused | Open a port, close it again, then connect to it |
| Reset | Hijack the connection, set linger to 0, close it, so the OS sends RST instead of FIN |
| DNS failure | A `.invalid` name, which is reserved and never resolves |
| TLS failure | `httptest.NewTLSServer`, whose self-signed cert isn't trusted by default |
| TLS success | The same server, with its cert added to the trusted list |

The tests are table-driven: each case is one row, and one loop runs them all. Adding a case is one line, and the table shows at a glance what's covered.

They run with `-race`, which catches two goroutines touching the same memory without a lock. The test servers already run handlers in their own goroutines, and Phase 2 adds many more.

## Known limits

- **One network's view.** A check runs from one machine, so a problem near that machine looks like the site is down. Probes in 3 regions with a majority vote fix this later.
- **DNS caching.** The system resolver can hide a fresh DNS outage until its cached answer expires.
- **No revocation check.** A cert that was cancelled early still shows as UP.
- **Only the site's own cert is checked for expiry.** An intermediate cert in the chain that expires first isn't caught until the handshake fails.
- **The text is searched in the page's source.** What JavaScript adds later isn't found.
- **A clean close is OTHER.** When the server closes politely (FIN) before answering, the reason is still `OTHER`.
