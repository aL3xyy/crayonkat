# 003 — Status page and alerts

Status: Draft · before the v0 deploy · written before the code

## Problem

CrayonKat checks sites and measures itself, but the results only go to log lines in a terminal. Nobody watches a terminal. Before it's useful to a normal person, it needs two things:

- **A status page** to see everything at a glance.
- **Alerts** that reach a phone when a site goes down and when it's back, because nobody keeps a page open all day.

The deploy waits until both exist.

## Scope

**In:**

- A status page served by CrayonKat itself: one binary, no separate frontend
- An in-memory store of the last 60 results per monitor
- Telegram alerts for DOWN and RECOVERED

**Out, for now:**

- Email alerts (next, after Telegram)
- Stored history, charts, and history that survives a restart (Phase 3, with a database)
- Login, and adding monitors from the page
- Multiple regions and the majority vote

## How results flow

The scheduler loop already receives every finished check. `Run` gets one new parameter, a callback:

```go
onResult func(m Monitor, res probe.Result, finishedAt time.Time)
```

It's called for every result, including ones drained during the shutdown grace period. `finishedAt` is when the worker finished the check: the worker records it next to `started`. The time the scheduler happens to receive the result would be wrong during the shutdown drain, where every result arrives at once.

**The callback must not block.** It runs on the scheduler's only goroutine, the one that hands out every job. Anything slow in it, like a Telegram call that hangs for 10s, would freeze all scheduling and show up as false lateness and skipped runs. So the callback only does two quick things:

1. Records the result in the store, which holds a mutex for a few microseconds.
2. Hands the result to the alerter with a non-blocking send on a buffered channel.

If the alerter's channel is ever full, that result is dropped for alerting and logged. Blocking the scheduler would be worse: every monitor would go blind, not just one alert. The alerter only does quick bookkeeping per result, so the channel only fills if something is badly wrong.

## Status page

Each monitor gets one row:

- name and a colored dot
- status, and the reason when it isn't UP
- latency
- when it was last checked ("checked 12s ago")
- an uptime bar of the last 60 checks, and the uptime % over those checks

A summary at the top says "All systems up" or how many monitors are down. The page refreshes itself every 30 seconds.

**Colors and uptime:**

| Status | Color | Counts for uptime as |
|---|---|---|
| UP | green | up |
| DEGRADED | yellow | up: the site answered, just slowly or with a cert expiring soon |
| DOWN | red | down |
| UNKNOWN | grey | left out: rate-limited or cancelled says nothing about the site |
| no check yet | grey, "waiting for first check" | left out, and not counted in the summary |

When every result is left out, there's no uptime % to show, so the page shows "–" instead of 0% or a division by zero.

**History** is the last 60 checks per monitor, kept in memory in a ring buffer: a fixed array where the newest result overwrites the oldest. That's 10 minutes on a 10s monitor and an hour on a 1m monitor, so the page says "last 60 checks", never "24h". It's lost on restart until Phase 3 adds a database.

**Privacy:** the page shows names only, never targets. Targets can be internal hosts like `tcp://db:5432`, and once the page is public anyone could read them.

**Access:** the server listens on `127.0.0.1:8080` by default, so only the machine itself can open it. Making it public is a deliberate `-addr` choice.

### Where the code goes

- **`internal/status`:** the store, the page logic (uptime, summary, "ago"), the template and the HTTP handler. These are logic, so they're tested there.
- **`cmd/crayonkat`:** only starting and stopping the server.

The handler only answers `GET /` exactly, so `/favicon.ico` and random paths get a 404. It renders the page into a buffer first and only then writes it, so a template error gives a clean 500 instead of half a page with status 200.

### Starting and stopping

- The port is opened with `net.Listen` **before** the scheduler starts. A taken port is then a normal startup error, and the program exits before checking anything.
- On SIGTERM, the server shuts down **at the same time** as the scheduler's 5s grace period, not after it, so the total stays under Docker's 10s kill. The shutdown uses its own context, because the signal context is already cancelled.
- The server sets read, write and idle timeouts, so a slow or stuck client can't hold a connection forever.

## Alerts

**Channel:** Telegram only, for now. It's free, arrives on a phone instantly, and needs a single HTTP call.

**Configuration** comes from environment variables, never from `monitors.json` or git:

- `CRAYONKAT_TELEGRAM_TOKEN`: the bot's token
- `CRAYONKAT_TELEGRAM_CHAT_ID`: where messages go

If they aren't set, alerts are off, and the startup log says so.

**Rules:**

- **DOWN** is sent after **2 failed checks in a row**. One failed check is often a blip, and alerting on it would make the alerts noise.
- **RECOVERED** is sent on the first UP or DEGRADED after a DOWN alert.
- **UP or DEGRADED resets the failure count,** so DOWN, UP, DOWN sends nothing.
- **UNKNOWN changes nothing,** not even the count, so DOWN, UNKNOWN, DOWN still alerts. Rate limits and shutdown cancellations happen often and say nothing about the site.

**A message** has the monitor's name, the status and reason, and for RECOVERED how long it was down. Never the target, for the same reason the page hides it.

The rules are shared with the outage list, and what was already sent is stored in the database, so a restart neither repeats an alert nor loses one ([006](006-history.md)). The status store stays a plain record of results, and the rules can be tested on their own.

**Sending:** a separate sender goroutine sends the messages, so a slow Telegram never reaches the scheduler or the alerter.

- **The alerter hands alerts to the sender without blocking,** the same way the scheduler hands results to the alerter. If the sender's queue is full, the alert is logged and dropped. Otherwise a stuck sender would fill the alerter's queue, and dropped results would break the "2 in a row" counts.
- **Alerts are batched.** Telegram allows about one message a second per chat. When the server's own network has a blip, every monitor goes DOWN at once, and one message per monitor would hit rate limits and leave RECOVERED messages stuck behind a backlog. So the sender collects alerts for a few seconds and sends one message: "3 down: shop, api, blog".
- **Retries:** each send gets a 5s timeout and up to 3 tries, with growing waits in between (backoff with jitter). A 429's wait time is used, up to 30s. If every try fails, the alert is logged and dropped.
- **The bot token is never logged.** It sits in the URL path (`/bot<token>/sendMessage`), and Go's URL errors print the whole URL. So send errors are logged without the URL, and a test checks the log never contains the token.

**Shutdown order**, so nothing panics and the process still stops before Docker's 10s kill:

1. `Run` returns, after the grace period has drained every result through `onResult`.
2. The alerter's channel is closed. It's closed only now, because closing it earlier would make the drain send on a closed channel and panic.
3. The alerter handles what's left, then closes the sender's channel.
4. The sender flushes what's queued, at the same time as the history writer ([006](006-history.md)), with a hard 3s deadline on its own context (`context.WithoutCancel`), since the signal context is already cancelled. Whatever can't go out in time is logged.

## Testing

- **Pure functions with table tests:** uptime %, the summary, "checked Xs ago", and the alert rules (two failures → DOWN, one failure only → nothing, recovery, DOWN-UP-DOWN → nothing, DOWN-UNKNOWN-DOWN → DOWN).
- **The store:** the ring buffer wraps at 60 and returns results oldest to newest after wrapping (65 records), a snapshot is a copy, monitors keep file order, a result for an unknown name is dropped, and Record and Snapshot run at the same time under `-race`.
- **The scheduler:** `onResult` gets every result, including one that finishes during the grace period.
- **The handler:** `httptest`: 200 with names and statuses on the page, no targets anywhere in it, 404 for other paths.
- **Telegram:** a fake Telegram server built with `httptest`: a normal send, a batch, a 429 with a wait time, a server that never answers, and a check that the token never shows up in the log.
- **Shutdown:** an alert queued at the stop still goes out within the 3s deadline, and nothing panics.

## Risks

- **A crash right after sending can repeat an alert.** The message went out, but the note that it did wasn't saved yet ([006](006-history.md)). Twice is better than never.
- **One location still means false alarms.** If the server's own network has trouble, every monitor looks down. "2 failures in a row" softens it; the real fix is the multi-region vote.
- **A public page shows monitor names.** Pick names you're fine with strangers seeing.
- **Telegram can be blocked or down.** Alerts are then lost, only logged. Email as a second channel helps later.
