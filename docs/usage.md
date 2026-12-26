# Using CrayonKat

The full guide: running it, the dashboard, flags, reaching it from other devices, and the `probe check` command.

## Running CrayonKat

`crayonkat` is the long-running program. It reads a list of monitors and checks each one on its own interval with a fixed pool of workers. Start it:

```bash
go run ./cmd/crayonkat
```

Then open the **dashboard** at <http://127.0.0.1:8080/admin> and add your sites: a website, a port, a domain or a certificate. Every change is saved to `monitors.json` and applied right away, no restart needed. The file is written safely (a temporary file, flushed to disk, then renamed over the old one), so a crash or a pulled plug never leaves half a file. Without a `monitors.json` it starts with an empty list; the startup log prints the full path it saves to.

New monitors go to the top of the list. Drag the dots in front of a row to change the order, or use the arrow keys on them; the status page follows the same order. Each monitor can also have a **picture**, picked in its form. It's cut to a small square and saved as a new PNG without hidden data like the GPS position of a photo, in the `crayonkat-pictures` folder next to the monitors file. Anyone who can open the Status page will see it.

You can also write the file by hand, or start from the example with `cp monitors.example.json monitors.json`. Don't do both while it runs: the next dashboard save overwrites hand edits.

```json
[
  {"name": "example site", "target": "https://example.com", "interval": "30s"},
  {"name": "example dns", "target": "dns://example.com"}
]
```

The interval defaults to 1 minute and can't be under 10 seconds. Targets use the same formats as `probe check`, plus `game://` for a [game server](#game-servers). Up to 10,000 monitors. The file is checked at startup: an unknown scheme (only lowercase `http`, `https`, `tcp`, `dns`, `tls` and `game`), a missing host or port, or two monitors with the same name stops it with an error instead of turning into a false DOWN later. It logs one line per check, and once a minute a summary of how late checks started:

```
level=INFO msg=check name="example site" status=UP reason="" latency=608ms lateness=6.6ms
level=INFO msg=lateness count=6 skipped_late=0 skipped_overrun=0 p50=7.4ms p99=8.9ms max=8.9ms
```

### What a page has to answer

A website counts as up when it answers with a status code below 400. Two optional fields make that stricter, in the dashboard's form or in the file:

```json
{"name": "shop", "target": "https://example.com", "expect_text": "Add to cart"},
{"name": "api", "target": "https://api.example.com", "expect_status": 401}
```

- **`expect_text`:** this text has to be on the page, or the site is `DOWN` with reason `TEXT_MISSING`. Pick one that's only there when everything works, like a product name. Upper and lower case matter, and it can't start or end with a space. It's looked for in the first megabyte of the page's source, so text that JavaScript adds later isn't found, and `&` may be written as `&amp;` there.
- **`expect_status`:** only this code counts as up, like `401` for an API behind a login. Any other good code is `DOWN` with reason `WRONG_STATUS`. Redirects are followed first, so it's the code of the page they end at.
- **They're private:** the status page only says that the text is missing or the code is wrong, not which ones you expect.
- **`expect_text` downloads the page** up to the text on every check. Without it, CrayonKat only waits for the start of the answer.

### Game servers

A game server can be a monitor too, with its own row, history and alerts. Turn on its "Status page" switch on the Connection page, or pick "Game server" in the dashboard's form. While the connection is being measured, the form shows your ping to each server of the game you pick, the fastest first. This works on Windows only for now. Nothing gets on the status page by itself, because everyone who can open that page sees it.

- **A check is a ping,** and up to three more if there's no answer. One lost ping is normal.
- **CS2, Dota 2, Deadlock, TF2 and Fortnite:** if all four stay without an answer, but Cloudflare or Google do answer a ping, the server is `DOWN` with reason `TIMEOUT`, and you get an alert like for a site.
- **All other games:** their own servers can't be pinged, so the ping goes to another server in or near the same city. If that one is silent, the game may still be fine. The check is `UNKNOWN` with reason `NO_PING`, shown as "No answer", and there's never an alert. The same goes for every game on a network that blocks pings, like some offices and VPNs.
- **Turning the switch off removes the monitor.** Turned on again, its saved history is back, only the bar with the last 60 checks starts empty. If you renamed or changed it in the dashboard, remove it there instead. The Connection page keeps measuring the server.

In the file, the target is the server's ID in [the list](../internal/servers/servers.json), like `game://cs2-bom2`.

### The status page

CrayonKat also serves a **status page** at <http://127.0.0.1:8080>. The headline says what matters first ("shop is down", "All 5 monitors up"), and each monitor gets a row with its status, a bar of its last 60 checks, the uptime % over them and its response time. Click a row to open its details: what went wrong and since when, the response (like `200 OK` or `Port open`), the average response time and what 95% of checks stay within, certificate expiry, the last outage and a response-time chart. There's a light, dark and system theme. The page refreshes itself every 30 seconds, but waits while a row is open. "Show all details" opens a page per monitor with its uptime over 24 hours, 7 days and 30 days, a list of its outages, a chart of the last 24 hours, its recent checks and min/max/avg/p95 response time. The last 60 checks per monitor come back after a restart. If CrayonKat was off for a while, a site shows "Waiting" until its next check, because the old result says nothing about now.

Targets are never shown by default, only names, so the page is safe to share. `-show-links` adds a "Visit site" link for `http(s)` monitors (without any password or query string in the address); `tcp://`, `dns://`, `tls://` and `game://` targets stay hidden even then.

Flags: `-monitors` (default `monitors.json`, see [where things are saved](#where-things-are-saved)), `-version` (print the version and stop), `-window` (Windows only, see [the window](#the-window-on-windows)), `-workers` (default `100`), `-show-links` (default off), `-db` (the history file, default `crayonkat.db` next to the monitors file), `-internet-hosts` (see [no internet](#no-internet)) and `-addr` (default `127.0.0.1:8080`, so only this machine can open the page). Use `-addr :8080` to make the page reachable from other machines, which is also what a Docker container needs, since a port mapping can't reach `127.0.0.1` inside it. The startup log then lists the machine's network addresses, like `http://192.168.1.20:8080`, to open from a phone on the same WiFi.

**The dashboard only works on the machine CrayonKat runs on**, because there's no login yet. It's turned off with `-addr :8080`, and then monitors are edited in the file. Even on localhost, requests that name another host (DNS rebinding), requests marked by a proxy or tunnel, and forms posted from other websites (cross-site request forgery) are refused. Don't point a reverse proxy or tunnel at the default `127.0.0.1:8080`: use `-addr :8080` for that, which turns the dashboard off. At the default address, the status page refuses other names on CrayonKat's own port too. A proxy that uses the same port number as CrayonKat, or port 80 with CrayonKat on port 80, gets that refusal as well.

**Other Windows accounts on the same PC can't open your dashboard.** They can still open the status page, where they see what any visitor sees. This needs CrayonKat to run in your account, as it does when you start it yourself. When it runs as a Windows service, and on Linux and macOS, everyone who can log in to the machine can open the dashboard. Someone with admin rights on the PC can always get to your files.

**Seeing it from anywhere:** [Tailscale](https://tailscale.com) puts your phone and the machine on one private network, so `http://<machine>:8080` works from anywhere without opening a port. [Cloudflare Tunnel](https://www.cloudflare.com/products/tunnel/) gives the status page a public link. Either way, run with `-addr :8080` so the page is reachable, and think before adding `-show-links` to a public page. Ctrl+C or `SIGTERM` stops it: no new checks start, running ones get 5 seconds to finish before they're cancelled, and the page stops at the same time.

### Where things are saved

The monitors, the history, the alert settings and the pictures are all in one folder. The bottom of the dashboard says which one.

- **With `-monitors`,** it's the folder of that file.
- **Otherwise it's the folder CrayonKat was started in.**
- **On Windows,** it's `%LocalAppData%\CrayonKat`, unless the folder it was started in already has a `monitors.json` or a `crayonkat.db`.

### The window on Windows

From v0.2.0 on, CrayonKat has its own window on Windows. Up to v0.1.2 it opens in the browser, next to a window with the log.

- **Closing it keeps CrayonKat running.** Its icon stays next to the clock, maybe behind the small arrow there. Click it to open the window again, on the page where you closed it. Right-click it and choose **Quit** to stop everything.
- **Switches at the icon:** the right-click menu also changes the protection and the DNS server, and turns Net Fusion, connection monitoring and alerts on or off. It follows the same rules as the pages. A small message tells you how a change of the protection, the DNS or Net Fusion went. An entry with "…" opens the page where you set it up first.
- **To stop it with the X instead,** turn off **Keep running when closed** in the settings, under General. Then nothing is checked and no alert is sent until you open it again.
- **Opening it a second time** brings the window that's already there to the front.
- **Links to other sites** open in your browser.
- **The log** is in `crayonkat.log` in the folder above. At 5 MB it becomes `crayonkat.old.log` and a new one starts.
- **Without a window,** for a server or the Task Scheduler: `-window=false`. From a terminal the log is shown there, otherwise it goes to the file.
- **It needs the WebView2 Runtime,** which comes with Windows 11 and most of Windows 10. Without it the page opens in your browser, and a small box stays open to stop CrayonKat.

## Docker

For a server. There's no finished image to download yet, so this builds one from the source (needs Docker with Compose 2.24 or newer):

```bash
git clone https://github.com/aL3xyy/crayonkat
cd crayonkat
cp monitors.example.json monitors.json   # put your own sites in it
docker compose up -d
```

The status page is on port 8080 of the machine. **The dashboard is off in Docker**, because there's no login yet and the page is open to other machines. So sites are added in `monitors.json`, and `docker compose restart` applies a change.

- **Who can see the page:** everyone who can reach port 8080. Docker opens the port past firewalls like `ufw`. With a reverse proxy or tunnel in front, change the port in `compose.yaml` to `"127.0.0.1:8080:8080"`.
- **Alerts:** put the [variables](#alerts) into `crayonkat.env` next to `compose.yaml`, then run `docker compose up -d` again.
- **Time zone:** UTC, unless there's a line like `TZ=Asia/Kolkata` in a file named `.env` next to `compose.yaml`.
- **The history** is in a Docker volume and survives updates and restarts. `docker compose down --volumes` deletes it.
- **Backup:** `docker compose stop`, then `docker compose cp crayonkat:/data ./backup`, then `docker compose start`.
- **Updating:** `git pull`, then `docker compose up -d --build`.
- **`127.0.0.1` in a target means the container,** not the machine it runs on. Use the machine's address in your network instead.
- **`monitors.json` has to be readable by others** (`chmod 644`), because CrayonKat doesn't run as root in there.
- **"monitors.json: is a directory"** means the file was missing at the first start, and Docker Desktop created a folder in its place. Delete that folder, create the file and start again.
- **Flags** go under `command` in `compose.yaml`, like `command: ["-show-links"]`.

## History

Results are saved in `crayonkat.db`, next to the monitors file, or wherever `-db` points. It's an SQLite database built into CrayonKat, so there's nothing to install.

- **What's kept:** every check for 48 hours (at least the last 60 per site), hourly totals for 90 days, and outages for as long as the site is listed. Older data is deleted on its own.
- **Outages:** two failed checks in a row. A single failure shows up red in the bars, but isn't an outage. If CrayonKat had no internet in between, the count starts over, once until the site answers again.
- **Uptime** is the share of checks that got an answer. Time when CrayonKat wasn't running doesn't count either way. A site that's newer than the 24 hours, 7 days or 30 days says since when it's been watched.
- **Renaming a site** in the dashboard keeps its history. A new address starts over, and so does a rename in the file.
- **Removing a site** keeps its history until it's too old. Add the same name and address again to get it back.
- **Backup:** stop CrayonKat, then copy the whole folder. **Dashboard** shows where it is. If you use `-db`, copy that file as well. While CrayonKat runs, the newest data can still be in the `crayonkat.db-wal` file next to the database. Keep the copy private: it can hold your alert links and tokens, and the key for the traffic modes (`crayonkat-tunnel.json`).
- **Docker:** keep the whole `/data` folder in a volume, not only the `crayonkat.db` file, because of that second file.
- **Where not to put it:** on a network drive, where SQLite can't work safely. Two CrayonKats can't use the same file, or every check would count twice: the second one says so and stops. The empty `crayonkat.db.lock` is for that.
- **If the file is damaged,** CrayonKat stops and says which file it is. It never deletes or replaces it. To start over, move it to another folder yourself.
- **If the disk is full,** the checks and the status page keep running, the dashboard says since when nothing was saved, and the log says how many checks are missing. The dashboard also tells you if the file gets damaged while CrayonKat runs.

## Alerts

CrayonKat can send a message to Discord, Slack, Telegram, ntfy or a webhook when a site goes down, when it's back, and before its certificate runs out. Open **Alerts** in the dashboard, pick one, and follow the steps there. **Send test message** tries it before you save. Nothing has to be restarted, and a site that's already down is reported right away.

- **Discord:** in the channel's settings, open Integrations → Webhooks → New Webhook, and copy its link.
- **Slack:** make an app at [api.slack.com/apps](https://api.slack.com/apps) (Create New App), switch on Incoming Webhooks, click Add New Webhook to Workspace, pick a channel, and copy the Webhook URL. In some workspaces an admin has to allow it. Slack hasn't been tried with a real workspace yet, so please open an issue if something doesn't work.
- **Telegram:** write `/newbot` to [@BotFather](https://t.me/BotFather) and paste the token it answers with. Then press Start in your new bot, and CrayonKat finds the chat on its own. For a group, add the bot to it and send a message starting with `/` there. Telegram hasn't been tried with a real bot yet, so please open an issue if something doesn't work.
- **ntfy:** push messages on your phone, without an account. Install the [ntfy](https://ntfy.sh) app, click **Suggest a topic** for a topic, and subscribe to the same one in the app. A site that's down comes with a higher priority than the rest, so it also pops up on the screen.
  - **The topic is like a password.** On ntfy.sh everyone who knows it can read along and write to it. The messages go through that server, which keeps them for 12 hours by default, so phones that were off still get them.
  - **Your own server** works with the whole address, like `https://ntfy.example.com/my-topic`, and an access token if it has a login. iPhones only get messages from it right away if it has [`upstream-base-url`](https://docs.ntfy.sh/config/) set.
- **Webhook:** for every other program or service. Paste its address, and it gets each message as [JSON](#webhook).

On the same page:

- **Pause:** the switch at the top stops all alerts and keeps your details. A site that's still down when you turn them on again is reported. One that came back during the pause isn't. A certificate that's still about to run out is reported too.
- **Remove:** deletes the saved link or token. If that channel was in use, alerts are off until you save another one.
- **Your own words:** write the text for "down" and for "back up" yourself, or start from a suggestion. `{name}`, `{reason}` (like "no answer in time"), `{since}` and, for "back up", `{duration}` are filled in, and `{name}` is always needed. An empty field means the standard text.

The details are saved in `crayonkat-alerts.json`, next to the monitors file. On Linux and macOS only you can read it. Keep it out of git: whoever has the link or the token can write as your bot. The page never shows them again.

**Without the dashboard** (a server, Docker), use environment variables. They win over the file:

```
CRAYONKAT_DISCORD_WEBHOOK=https://discord.com/api/webhooks/…
```

or

```
CRAYONKAT_SLACK_WEBHOOK=https://hooks.slack.com/services/…
```

or

```
CRAYONKAT_WEBHOOK_URL=https://example.com/hook
```

or

```
CRAYONKAT_NTFY_TOPIC=my-secret-topic
CRAYONKAT_NTFY_TOKEN=tk_…   # only for a server with a login
```

or

```
CRAYONKAT_TELEGRAM_TOKEN=123456:ABC-def
CRAYONKAT_TELEGRAM_CHAT_ID=987654321
```

To find the Telegram chat id by hand, open `https://api.telegram.org/bot<token>/getUpdates` in a browser after writing to the bot. It's the number after `"chat":{"id":`, and group ids start with a minus.

Put them in a file named `crayonkat.env` that only you can read (`chmod 600 crayonkat.env`), and start CrayonKat with it:

- **Linux and macOS:** `set -a; . ./crayonkat.env; set +a; ./crayonkat`
- **Windows (PowerShell):** set each with `$env:CRAYONKAT_DISCORD_WEBHOOK = "…"`, then start it from the same window
- **systemd:** `EnvironmentFile=/path/to/crayonkat.env` in the service
- **Docker:** `compose.yaml` reads it on its own, and `docker run` takes `--env-file crayonkat.env`. Leave out quotes around the values

The log says `alerts on` when the channel answers. A webhook isn't asked first, and ntfy only if its server is there, so other mistakes show up with the first message. Settings that can't be right stop CrayonKat with an error.

**What gets sent:**

- **Down:** after two failed checks in a row, with the reason. **Back up:** on the first answer, with how long it was down.
- **Certificate:** 14, 7, 3 and 1 days before it runs out, once each, for `https://` and `tls://` sites. A site you add with 5 days left gets one message right away, then the ones for 3 and 1. A renewed certificate starts over. Certificates that are only valid for a few days get warnings every time, because they're always close to the end.
- Sites that go down within a few seconds share one message, with a line for each.
- Messages have the site's name, never its address.
- If the channel can't be reached, CrayonKat tries again until it works, and the Alerts page says why it didn't. If the site is back by then, you get one message that says it was down.
- A restart doesn't repeat an alert. After a crash, one can arrive twice.
- If the machine or its internet is off, no alert can get out. CrayonKat can't report its own outage.

### Webhook

Each message is a `POST` with JSON like this:

```json
{
  "text": "🔴 Shop has been down since 14:02 (no answer in time)",
  "test": false,
  "events": [
    {"type": "down", "name": "Shop", "reason": "TIMEOUT", "since": "2026-03-01T13:02:00Z"}
  ]
}
```

- `text` is what the other channels show, with your own words if you wrote some.
- `events` has one entry for each site, and `type` says what happened: `down`, `up` (also has `until`) or `certificate` (has `name` and `expires`). Times are in UTC. More fields can be added later, so skip the ones you don't know.
- `test` is true for the test message. Its sites are made up.
- **Any answer from 200 to 299** counts as received. With anything else CrayonKat tries again, and with a `Retry-After` header it waits that long, up to an hour. The same message can then arrive twice.
- **Redirects aren't followed,** because the address can have a secret in it.
- A name and password work too, as `https://name:password@example.com/hook`.
- Your sites' addresses are never in it, only their names.

## No internet

If the machine CrayonKat runs on loses its internet, every site would fail its check, and the history would be full of outages that never happened. So when a check gets no answer at all (a timeout, a failed name lookup or another network error), CrayonKat tests its own connection by opening a connection to `1.1.1.1:443` (Cloudflare) and `8.8.8.8:443` (Google). If neither answers, the check is `UNKNOWN` with reason `NO_INTERNET`: shown as "No internet", left out of the uptime, and no alert. The dashboard says since when, and the log says when it's back.

- **Only when nothing answered.** A refused connection, an HTTP error or a bad certificate came from the site, so they count as `DOWN` as always.
- **Only for targets out on the internet.** A private IP (like `192.168.1.10`), `localhost`, a one-word name or a name ending in `.local`, `.lan`, `.home.arpa` or `.internal` doesn't need the internet, so its failures are always `DOWN`.
- **Only when nothing says the internet works.** "No internet" needs both: one of the hosts answered at some point since CrayonKat started (a site answering makes it test them once, in the background), and no site on the internet answered while the failed check ran. On a network that blocks the hosts, failures stay `DOWN`, the log says so once, and the hosts are tried again every 5 minutes. The costs: if CrayonKat starts while the internet is already down, failures count as `DOWN` until it's back; and with a single monitor, hosts that get blocked after they worked would hide its outages, so then turn the check off.
- **One test at a time.** "No internet" is used for 10 seconds, and "the internet works" for one second and only for checks that were already running, so 50 sites timing out together cause one test.
- **What's sent:** a TCP connection that's opened and closed, nothing else. Cloudflare and Google see your IP address.
- **Other hosts:** `-internet-hosts 9.9.9.9:443,1.1.1.1:443`. They have to be IP addresses: a name would need DNS, and a broken DNS would then look like no internet. Any one of them answering means online.
- **Turning it off:** the "Internet check" switch in Settings (saved in `crayonkat-internet.json`), or `-internet-hosts ""` on a server without the dashboard. Then every failure counts as `DOWN`.

## Your connection

The **Connection** page in the dashboard shows if a lag is your WiFi, your provider or the game server. It works on Windows only for now, and only on the computer CrayonKat runs on. Nothing is measured until you press **Start**. After that it keeps going, also after a restart, until you press **Stop**.

- **What's sent:** one small ping a second to your router, to Cloudflare or Google, and to each game server in your list. While a test, a checkup or a route check runs, it's more for a few seconds. When you pick a game in a list of servers, its servers get one ping each.
- **Your games:** CrayonKat notices when you start a game from the list, picks its server and adds one if there's none yet. For that it reads the names of the running programs every 5 seconds, like the Task Manager. It never opens a game or reads its memory. "Detect games automatically" turns this off. Net Fusion still does it while it's on, because it has to pause for games.
- **Anti-cheat:** CrayonKat stays outside of your game, because anti-cheat software looks for programs that read or change it. No game company has approved CrayonKat, so there's no guarantee. Net Fusion and the traffic modes on the DNS page, except Local proxy, use a virtual network adapter, like VPN apps do. If your game doesn't allow VPNs, turn them off before you play.
- **Only CS2, Dota 2, Deadlock, TF2 and Fortnite** have servers that can be pinged. Even there, the match itself runs on another server, so the ping in your game can be a few milliseconds higher or lower. Use CrayonKat's number to see whether your connection is steady. For the other games the ping goes to another server in or near the same city, so your ping in the game can be slightly different. Not every maker says where its servers are. For Apex Legends, ARC Raiders, Battlefield 6, Call of Duty, Delta Force, Escape from Tarkov, League of Legends, Overwatch, PUBG, Rainbow Six Siege, Rocket League, The Finals and Valorant the cities are from lists other people made, so one can be missing or wrong. [The design note](design/008-connection.md#the-server-list) names the source for each game.
- **Who runs a server** and its IP address are in the game server's box at the top. The button next to its name shows the city and the server's address too. The IP address is the one CrayonKat pings right now, and it can change.
- **What a spike looks like is a good guess.** CrayonKat compares your router, the internet and the server in the same second. It can see that your WiFi was slow, but not why.
- **Route map:** it shows where your traffic goes on its way to the game server. It starts at your approximate location, which Cloudflare gets from your internet address. That can be a city nearby. **Your location** corrects it with a click on the map, and what you choose stays on your computer. With a VPN the location isn't looked up, because it would be the VPN's. CrayonKat looks for the routers on the way when a game starts, again after new spikes, and when you select a server on the page for the first time. **Check route** does it whenever you want. For every route on the page it then finds out where the routers are: it asks your DNS server for their names, because many large networks put the city in the name, RIPE NCC for the place it measured, and Team Cymru, through Cloudflare, for the company that runs them. Then Globalping lets computers in the cities it could be in ping the router: a reply in 1.5 ms means that it's within about 150 km, because a signal needs at least 1 ms for every 100 km there and back. The box about a router shows these pings. Some routers ignore them. Your DNS server, RIPE NCC and Globalping get the addresses of the routers, and Cloudflare and Team Cymru the first three parts of them. Globalping also gets the names of the cities to ping from, which can include the city of your game server. RIPE NCC, Globalping and Cloudflare see your own IP address too, like any website you open. What Globalping measures is public for up to six months: the address of the router, the cities and the pings, but not who asked. Each router is only looked up once in 30 days, and a failed one again after an hour. CrayonKat keeps the answers for 30 days in `crayonkat-routers.json`. **High** confidence means that two independent sources agree, **Medium** that one names the city and your ping fits the distance. **Low** means that it only comes from a measurement too far away or from a router next to it with the same ping, so it can be wrong. High is green, Medium yellow and Low red. A city your ping rules out isn't shown. Every location is a city, not an exact address. Click a dot to see the evidence. The small dots are in the right order, but not at their real position. The light is slower than your real traffic, so you can follow it. "Show all steps" lists every router. Some don't respond, which is normal.
- **Detours:** the same check compares your ping to your game server with other servers in the same city. If yours is a lot slower, your traffic takes a longer path than necessary. The map then shows both, and "Copy results for your provider" gives you a text to send them. **Recent detours** below the map has your last 5 games with a detour and their routes. Open one to see every step, and **Show on map** draws it again. Games from before version 0.9 only have the two pings.
- **The checkup** is in **Settings**. Its busy line test uses up to 1 GB of data, and there's a switch to leave it out. It downloads from and uploads to Cloudflare (`speed.cloudflare.com`), and the DNS part asks your own DNS server and Cloudflare's (`1.1.1.1`).
- **"Your provider"** in the Internet box is the ping to a router inside your provider's network, every 5 seconds. If it's low while the ping above it is high, the slow part comes after that router. A speed test with a server close to you can still look good then. Some providers' routers don't answer, and it isn't there with a VPN.
- **Model and WiFi name** in the router box: CrayonKat asks your router about once an hour while the page is open, or every 5 minutes if it got no name, over UPnP and on its own web page, without a password. Not every router says it. The WiFi name comes from Windows. Neither leaves your computer.
- **"Ping to"** in the Internet box says who answers those pings, Cloudflare or Google. **Switch** changes to the other one, and the numbers start over. If the one you picked doesn't answer, CrayonKat uses the other. The longer history has the pings to both. Cloudflare has servers in many cities, and your provider's network picks one, not always the nearest. CrayonKat asks Cloudflare which one it is every 10 minutes while the page is open. The ping of a speed test can be different, because it uses other servers.
- **Your provider's name** only shows if you click "Show your provider". It's looked up through Cloudflare and Team Cymru, which gets part of your IP address.
- **VPN and DNS:** the Internet box says if your traffic goes through a VPN, like Cloudflare WARP, and which DNS you use, like Cloudflare or Google. It only reads your Windows settings. With more than one DNS server it names them all. It can't see a DNS that's set in your router or your browser.
- **Riot's messages:** with a Valorant server in the list, CrayonKat reads Riot's status page every 5 minutes while the Connection page is open.
- **What's kept:** single pings for 7 days, sums for each minute for 90 days, outages for a year, your last 10 games, and your last 5 games with a detour and their routes. A new one replaces the oldest. All of it stays on your computer.
- **Moving cards:** drag a card by the grip on its top edge, which shows when the pointer is on the card. The arrow keys move it too, once the grip has focus. Dropped in the middle of a card that shares a row, it swaps places with it. At the top or bottom edge it gets a row of its own.
- **Changing the width:** drag the side edge of a card. The one next to it makes room, down to a width where everything in it still fits. Further than that, the card takes the whole row. A card with a whole row makes room for the nearest one when you pull it in. The left and right arrow keys work too, once the edge has focus. Pairs directly below each other keep the same split, so there are no gaps. **Reset layout** brings back the usual order and widths.

## Net Fusion

The **Net Fusion** page uses all your internet connections at once, like your home line and a phone. It works on Windows only for now, and only on the computer CrayonKat runs on.

1. Connect a second line. For a phone, turn on USB tethering or its hotspot, and use mobile data.
2. Press **Test my speed**. Net Fusion uses the result to give each line what it can carry. Without it, only the line Windows would use anyway gets a full share. Test again when you connect something else.
3. Press **Start**, and click **Yes** when Windows asks. CrayonKat needs that to change where your traffic goes, and only a small helper gets those rights.

- **What gets faster:** everything that opens many connections, like Steam, game updates, browsers and torrents. A single connection stays on one line.
- **It needs separate lines.** WiFi and cable from the same router share one.
- **Games:** it pauses when a game CrayonKat knows starts, and comes back 30 seconds after you close it. For any other game, press **Stop** first.
- **VPNs:** turn them off first.
- **Mobile data:** your phone's data gets used, for the test too. The page shows the most a test can use. The test downloads from and uploads to Cloudflare. While Net Fusion is on, it also connects to Cloudflare and Google regularly to see which lines work.
- **Starting and stopping** cuts open downloads for a moment. Quitting CrayonKat puts everything back. Only if Net Fusion's own helper crashes, Windows' Mobile Hotspot may not share your internet until you start Net Fusion again or restart the PC.
- **After uninstalling,** the folder `CrayonKat Net Fusion` stays in Program Files. You can delete it.

## DNS

DNS turns names like `example.com` into addresses. The **DNS** page switches between the one your router gives you, Cloudflare, Google, Quad9 and your own, and can encrypt what you look up. It works on Windows only.

- **What it changes:** the setting in Windows, for the connection you use now. WiFi and cable each have their own. It stays after you close or uninstall CrayonKat, and **Automatic** puts the usual one back.
- **Windows asks each time,** because it needs admin rights. A small helper gets them, sets the DNS and ends.
- **Reset** puts back what the PC had before CrayonKat's first change, also after a restart. If you change the DNS in the Windows settings in between, that counts as the new start.
- **If you had set one by hand,** it's saved and shows up as "Your own", so you can go back to it.
- **Add your own** saves a DNS under a name, like one at home that blocks ads. It needs a name and an IPv4 address, IPv6 is optional. CrayonKat asks it before switching, and changes nothing if there's no answer. It can't be encrypted yet, so picking it turns HTTPS or TLS off.
- **Without an IPv6 address** Windows also asks your router over IPv6, if your network has it. An ad blocker then misses some lookups.
- **On another network** a DNS at home doesn't answer, and no website opens. Go back to Automatic there.
- **Clear cache** makes Windows forget the addresses it looked up. Every change on this page does that too. Windows asks for your OK. Browsers keep a few addresses of their own.
- **Off** asks the usual way, over UDP. Your provider and anyone on the same WiFi can see which sites you look up.
- **DNS only (HTTPS)** and **DNS only (TLS)** encrypt that. They work with Cloudflare, Google and Quad9, and nothing has to be installed. HTTPS needs Windows 11, TLS needs version 24H2. The addresses you then connect to can still be seen.
- **DNS only stays on** when you close CrayonKat.
- **CrayonKat tries it first,** because some networks block encrypted DNS, and Windows would then find no website at all. If there's no answer, nothing is changed. If a network you join later blocks it, pick Off or press Reset.
- **TLS counts for the whole PC.** Windows keeps HTTPS for each connection, but TLS for each server. If WiFi and cable both use Cloudflare, TLS on one means TLS on the other, and Off on one turns it off on both.
- **Compare speeds** uses UDP and asks each of them for five well-known sites, like `www.wikipedia.org`. Nothing is sent before you click it. Your router remembers sites it was asked for, so it's often the fastest.
- **It doesn't change the ping in games.**
- **The server can't be switched** with a VPN on, which picks the DNS itself, or on a WiFi network that has its own DNS in the Windows settings. On a PC with a fixed IP address there's no Automatic, because no router gives it a DNS.
- **A login page of a hotel or train WiFi doesn't open?** Go back to Automatic, those often need it.
- **Browsers** can use a DNS of their own. Look for "secure DNS" in their settings.

### Traffic through Cloudflare

The other modes on the DNS page send your traffic through Cloudflare's free WARP network, encrypted. They have the names of the WARP app, but you don't need that app.

| Mode | What goes through Cloudflare |
|---|---|
| **Traffic and DNS (UDP)** | Everything. The usual choice |
| **Traffic and DNS (TLS)**, **(HTTPS)** | Everything, and your lookups are encrypted once more inside |
| **Traffic only** | Everything but your DNS, which stays what it was |
| **Local proxy** | Only programs you set to `127.0.0.1:40000`, over SOCKS5 or HTTP |

- **The first time,** CrayonKat asks if you agree to Cloudflare's [terms](https://www.cloudflare.com/application/terms/) and [privacy policy](https://www.cloudflare.com/application/privacypolicy/). Then it makes a free account for this PC, without a name or email, and saves it in `crayonkat-tunnel.json`. That file has a private key, so don't share it.
- **What changes:** your provider only sees that you use Cloudflare. Cloudflare sees what your provider saw before. Websites see one of Cloudflare's addresses, but it isn't made to hide where you are.
- **Windows asks each time** you turn on one of the traffic modes. The local proxy needs no OK.
- **It ends with CrayonKat.** Your normal connection comes back when you quit it, and also if it crashes. Then your traffic goes the usual way without a warning, so don't rely on it where that would be dangerous.
- **Your home network** isn't sent through it. Printers and your router's page work as before, by their IP address. Names that only your router knows, like `fritz.box`, need **Traffic only**.
- **It doesn't connect?** Some networks block this. Then nothing is changed.
- **IPv6** goes through Cloudflare too. If Windows can't set that up, CrayonKat blocks IPv6 while the mode is on, so nothing goes around Cloudflare. Sites that also have IPv4 open as usual. On a network that only has IPv6, these modes can't connect.
- **On WiFi you don't trust,** no mode can protect everything. Whoever runs the WiFi can make some of your traffic skip Cloudflare. They could then see which sites you visit and read anything that isn't encrypted. Websites that use https stay encrypted.
- **Not together** with Net Fusion or another VPN. The local proxy works next to both.
- **Games:** the route to the server is another one, so your ping can get better or worse. The Connection page shows it.
- **Cloudflare can change, limit or block this** at any time. CrayonKat isn't made by them.

## Updates

When it starts and then every 6 hours, CrayonKat looks for a newer version on GitHub. If there is one, a popup shows what's new in it once, with a **Download** button. A dot on Settings leads there after that, and the log says so too. **Check now** in Settings looks right away. Your monitors and history stay where they are.

- **In the Windows app** (from v0.2.0 on) the button is **Install**. CrayonKat downloads the new version, checks it, closes, and opens again as the new one. If the new one doesn't start within 30 seconds, the old one comes back by itself. Nothing is ever installed without a click.
- **Everywhere else,** and up to v0.1.2, download the new file and start it in place of the old one.

- **What's sent:** two plain downloads from GitHub, `release.json` and `release.json.sig`, and the program itself when you press Install. GitHub sees your IP address, like for any visit. No version, ID or anything about your monitors is sent.
- **Turning it off:** the "Check for updates automatically" switch in Settings. The choice is saved in `crayonkat-updates.json`, next to the monitors file. Check now still works while it's off.
- **Animations** can be turned off or made slower or faster in Settings. They start off if your system asks for reduced motion. Each browser remembers its own choice, like the theme. While another program is in front, the cat and the moving lines pause. Only the red pulse of an outage goes on.
- **Settings** is on every page, also the status page, but only on the computer CrayonKat runs on: at the bottom of the sidebar, or behind the gear in a narrow window. Visitors of a shared status page don't see the menu, the settings or a version.
- **Questions** in Settings has short answers to common questions, like why a game shows a different ping.
- **Only real releases look.** A build from source between versions never does.
- **Every release is signed** with a key that's never on GitHub, and CrayonKat only shows a version it can check the signature of. Someone who took over the GitHub account couldn't make it show a fake one. Install also compares the download with the SHA-256 in the signed list, and deletes it if it's different.

**Checking a download yourself:** get `release.json` and `release.json.sig` from the same release as your file. Then check the signature, and compare the SHA-256 of your file with the one in `release.json`:

```bash
echo 'crayonkat ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAMva2VchPSaBC9YjEs7DsvkDS1DXK/Sems6W8qm67ln' > allowed
ssh-keygen -Y verify -f allowed -I crayonkat -n crayonkat-release -s release.json.sig < release.json
sha256sum crayonkat-linux-amd64
```

The first command must print `Good "crayonkat-release" signature`. The key is the release key; the spare one, used only if the first is ever lost, is `AAAAC3NzaC1lZDI1NTE5AAAAIKIz7iM0s0xzGG8yceLSy8he9as3wsVbzgZNEMM3B20u`.

## Checking one target from the terminal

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
| The wrong status code or a missing text, when a monitor expects one (not with this command) | `DOWN` with reason `WRONG_STATUS` or `TEXT_MISSING` | `2` |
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
