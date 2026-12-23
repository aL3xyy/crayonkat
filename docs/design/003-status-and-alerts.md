# 003 — Status page and alerts

Status: Built · the alerts part was updated on 2026-12-19 to match the code, certificates were added on 2026-12-20

## Problem

CrayonKat checks sites and measures itself, but the results only go to log lines in a terminal. Nobody watches a terminal. Before it's useful to a normal person, it needs two things:

- **A status page** to see everything at a glance.
- **Alerts** that reach a phone when a site goes down and when it's back, because nobody keeps a page open all day.

The deploy waits until both exist.

## Scope

**In:**

- A status page served by CrayonKat itself: one binary, no separate frontend
- An in-memory store of the last 60 results per monitor
- Discord, Slack or Telegram alerts for DOWN and RECOVERED, and before a certificate runs out

**Out, for now:**

- Email and webhook alerts
- Stored history, which has its own design now ([006](006-history.md))
- Login, and adding monitors from the page ([004](004-dashboard.md))
- Multiple regions and the majority vote

## How results flow

The scheduler loop already receives every finished check. `Run` gets one new parameter, a callback:

```go
onResult func(m Monitor, res probe.Result, finishedAt time.Time)
```

It's called for every result, including ones drained during the shutdown grace period. `finishedAt` is when the worker finished the check: the worker records it next to `started`. The time the scheduler happens to receive the result would be wrong during the shutdown drain, where every result arrives at once.

**The callback must not block.** It runs on the scheduler's only goroutine, the one that hands out every job. Anything slow in it, like a Telegram call that hangs for 10s, would freeze all scheduling and show up as false lateness and skipped runs. So the callback only does two quick things:

1. Records the result in the store, which holds a mutex for a few microseconds.
2. Hands the result to the history writer ([006](006-history.md)), which works out if an outage started or ended and tells the alerter. The alerter only adds it to a list in memory.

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

**History** is the last 60 checks per monitor, kept in memory in a ring buffer: a fixed array where the newest result overwrites the oldest. That's 10 minutes on a 10s monitor and an hour on a 1m monitor, so the page says "last 60 checks", never "24h". After a restart they're read back from the history file ([006](006-history.md)).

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

**Channel:** Discord, Slack, Telegram, ntfy or a webhook, one at a time. The first four are free, arrive on a phone instantly, and need a single HTTP call. Discord (added 2026-12-19) only needs one link. One at a time, because "this alert was sent" is stored once per outage; two channels where only one works would need that per channel.

**Configuration** is on the dashboard's Alerts page (added 2026-12-19; a file to edit was too hard to find). It's saved in `crayonkat-alerts.json`, readable only by its owner, not in `monitors.json`, which people share and paste.

- **Changes apply right away.** The alerter always runs, and its way to send can be swapped or taken away. After a change it tries at once instead of waiting out the old pause.
- **Every change is one locked step:** read, change, check, write, use. Otherwise a save that started before a Remove could bring the removed secret back.
- **Pausing keeps everything and sends nothing,** also after a restart or a save. A site that's still down when alerts go on again is reported. What ended during the pause is dropped, and the page says so.
- **Removing a channel** deletes its details from the file. If it was in use, alerts are off until another one is saved. They never move to another saved channel on their own, where nobody might expect them.
- **The page never gets a saved secret back,** only whether there is one.
- **Only Discord's and Slack's own addresses are accepted** as a webhook, and only the path is used. Otherwise the test button would send requests to any address.
- **Finding the Telegram chat:** the page asks `getUpdates` until someone wrote to the bot, so nobody has to look up an id.

Without the dashboard there are environment variables, which win over the file:

- `CRAYONKAT_DISCORD_WEBHOOK`: the link, or
- `CRAYONKAT_SLACK_WEBHOOK`: the link, or
- `CRAYONKAT_WEBHOOK_URL`: the address, or
- `CRAYONKAT_NTFY_TOPIC`: the topic or its address, and `CRAYONKAT_NTFY_TOKEN` for a server with a login, or
- `CRAYONKAT_TELEGRAM_TOKEN`: the bot's token
- `CRAYONKAT_TELEGRAM_CHAT_ID`: where messages go

If nothing is set, alerts are off, and the startup log says so. Half of the Telegram pair, two channels at once, or a value that can't be right is a startup error. They aren't flags, because everyone on the machine can read the flags of a running program.

At startup CrayonKat asks the channel if it works (`getChat`, or a `GET` on the webhook), so a typo shows up in the log right away and not during the first outage. That happens in the background and never stops the program: without internet, the checks still have to run.

Slack (added 2026-12-23) has no way to ask, so it gets an empty text, which never shows up in the channel. It looks at the link before the text: a made-up link got `no_team` (tried 2026-12-23), so `no_text` should mean that the link is fine. That half is from the docs, it hasn't been tried with a real workspace.

**The plain webhook** (added 2026-12-23) is for everything else, so it breaks two rules of the others:

- **Any address is fine,** also `http` and one at home, because that's where people's own programs run. Only someone at this computer can set it. Redirects aren't followed, and what the server answers is never shown, only the status code. Errors are in our own words, because Go's can have the address in them.
- **The whole address is a secret,** also the host name. Some services put the key there.

It gets the text and the events behind it, so a program doesn't have to read sentences. The names in the JSON can't change anymore, other people's programs depend on them. At startup it isn't checked: nobody knows what a request would set off, and a plain connection says little (behind a proxy it even fails when the messages work).

**ntfy** (added 2026-12-23) is the only one made for push messages, and needs no account:

- **The topic is the password** on ntfy.sh, so the page makes up a random one (60 bits) and never shows it again after saving.
- **A new topic drops the saved token.** It can be on another server, and that one mustn't get it.
- **"Down" has priority 4 of 5,** everything else 3. With 5 the phone vibrates much longer, too much for a site that's down for a minute at night.
- **4,096 bytes** is the limit. The docs say that longer messages arrive as a file, but ntfy.sh refused one with 4,097 bytes (tried 2026-12-23), so it would never arrive. They're cut by bytes: 1,990 Chinese characters are almost 6,000 bytes.
- **At startup** it asks `/v1/health` if the server is there. Asking about the topic or the token isn't possible without sending something.

**Rules:**

- **DOWN** is sent after **2 failed checks in a row**. One failed check is often a blip, and alerting on it would make the alerts noise.
- **RECOVERED** is sent on the first UP or DEGRADED after a DOWN alert.
- **UP or DEGRADED resets the failure count,** so DOWN, UP, DOWN sends nothing.
- **UNKNOWN changes nothing,** not even the count, so DOWN, UNKNOWN, DOWN still alerts. Rate limits and shutdown cancellations happen often and say nothing about the site.

**A message** has the monitor's name, the reason and since when it's down, or for RECOVERED how long it was down. Never the target, for the same reason the page hides it.

**Own texts:** one for "down" and one for "back up", each for one site. `{name}`, `{reason}`, `{since}` and, for "back up", `{duration}` are filled in.

- **Many sites** still share one message: a heading like "3 sites are down", then the text once per site. The 🔴 and 🟢 in front are fixed, so down and up always look different.
- **A text without `{name}`, with an unknown placeholder or with more than 200 characters is refused** when it's saved, not during an outage.
- **Too many sites for one message** are left out whole, with "and 12 more". Cutting off the end could hide that some sites are back, and they'd still count as reported.
- **It's plain text.** Discord's and Slack's formatting and mentions are escaped or turned off, because names go through the same way.
- **No live preview.** It would need the same code again in JavaScript. The test message shows the real result.

### Certificates

A warning goes out when a certificate has **14, 7, 3 and 1 days** left, once each. Every check of an `https://` or `tls://` site already brings the expiry date along, so this needs no extra connection.

- **Only the tightest limit counts.** A site that's added with 5 days left gets the warning for 7, not the one for 14 as well. The same goes for limits that pass while CrayonKat is off.
- **What went out is stored per site and expiry date** (`cert_warnings`, [006](006-history.md)). A renewed certificate has a new date, so nothing has to be reset.
- **Why not one "last warned" per site, reset when the certificate changes:** behind a load balancer, two servers can have different certificates. Checks would see them in turns, and every turn would reset it and warn again.
- **What's due isn't stored, only what was sent.** Each check works it out again, so a warning that didn't get out before a restart comes with the first check after it. If the certificate is renewed while a warning waits to be sent, the warning is dropped.
- **No two checks in a row needed,** unlike DOWN: an expiry date isn't a blip.
- **A check without a date changes nothing.** After a redirect to another site there's none either, because it would be that site's certificate.
- **The same message as everything else,** in its own group with a 🟠. The text is fixed for now.

**What it doesn't do:** certificates that are only valid for about a week are always inside the 7 day limit, so every renewal sends a warning. The pages have the same problem. Fixing it needs the start date too, to compare with the whole lifetime. And a site that's removed and added back while CrayonKat runs is warned about again.

### After a restart

The rules are shared with the outage list, and what was already sent is stored in the database, so a restart neither repeats an alert nor loses one ([006](006-history.md)). The status store stays a plain record of results, and the rules can be tested on their own.

**Sending** happens on the alerter's own goroutine, so a slow Telegram never reaches the scheduler.

- **Alerts are batched.** Telegram allows about one message a second per chat. When the server's own network has a blip, every monitor goes DOWN at once, and one message per monitor would hit rate limits. So the alerter waits 5 seconds and sends one message, with the first 10 names per group.
- **Nothing is dropped.** The first plan was to give up after 3 tries. But when the network at home is down, every site looks down and no message gets out, so exactly those alerts would be lost. Now an alert stays until it's sent. The wait between tries doubles from 5 seconds to 5 minutes, plus a random bit. A 429's wait time is respected.
- **What's sent is the current state, not a queue of old messages.** The alerter keeps one entry per outage. If a site is back before its DOWN alert got out, there's one message: "shop was down for 12 min, and is back up". So the list can't grow without end either.
- **A removed site** sends nothing more. Nobody knows if it came back.
- **The bot token is never logged.** It sits in the URL path (`/bot<token>/sendMessage`), and Go's URL errors print the whole URL. So the URL and the token are taken out of every error. Redirects aren't followed, because that could show the URL to another server.

**Shutdown order**, so nothing is lost and the process still stops before Docker's 10s kill:

1. `Run` returns after the 5s grace period, when every last result went through `onResult`.
2. The alerter tries once more to send what's waiting, for 2s at most. It has its own context (`context.WithoutCancel`), since the signal context is already cancelled.
3. The history writer saves, for 2s at most. It's last so it can note which alerts went out. Whatever wasn't sent goes out after the next start.

## Testing

- **Pure functions with table tests:** uptime %, the summary, "checked Xs ago", and the alert rules (two failures → DOWN, one failure only → nothing, recovery, DOWN-UP-DOWN → nothing, DOWN-UNKNOWN-DOWN → DOWN).
- **The store:** the ring buffer wraps at 60 and returns results oldest to newest after wrapping (65 records), a snapshot is a copy, monitors keep file order, a result for an unknown name is dropped, and Record and Snapshot run at the same time under `-race`.
- **The scheduler:** `onResult` gets every result, including one that finishes during the grace period.
- **The handler:** `httptest`: 200 with names and statuses on the page, no targets anywhere in it, 404 for other paths.
- **Telegram:** a fake Telegram server built with `httptest`: a normal send, a 429 with a wait time, a refusal, and a check that the token never shows up in an error.
- **The alerter:** batches, retries and waits, with a fake clock (`testing/synctest`), and what's told again after a restart.
- **Shutdown:** an alert from right before the stop still goes out, and a stuck send is broken off after 2s.

## Risks

- **A crash right after sending can repeat an alert.** The message went out, but the note that it did wasn't saved yet ([006](006-history.md)). Twice is better than never.
- **One location still means false alarms.** If the server's own network has trouble, every monitor looks down. "2 failures in a row" softens it; the real fix is the multi-region vote.
- **A public page shows monitor names.** Pick names you're fine with strangers seeing.
- **Telegram can be blocked or down.** Alerts then wait until it works again. Email as a second channel helps later.
- **A site that goes up and down all the time** sends two messages each time. Two failures in a row soften that, but nothing limits it yet.
- **An outage can end right before a stop, with no alert sent.** If the last try fails too, it's never reported. After a restart it looks like any old outage from before alerts were turned on, and reporting all of those would be worse. It's still in the outage list.
- **CrayonKat can't report that its own machine is off.**
