# 008 — Your own connection: router, internet, game server

Status: In progress · written before the code. Covers the ping loop, the three boxes and what gets saved

## Problem

CrayonKat watches other people's servers. When a game stutters or a call breaks up, the question is a different one: **is it my WiFi, my provider, or their server?** A speed test doesn't answer that. It shows one moment, usually after the problem is over, and it doesn't say where the problem is.

The [internet check](../usage.md) only runs when a site doesn't answer, to tell a dead connection from a dead site. It says nothing about a slow or shaky one.

## Scope

**In:**

- A small ping every second to your router, the internet and the game servers you add
- A Connection page with a box for each: ping, jitter, lost pings, and which one looks like the problem
- Saving the results, so the features after this one have data from day one

**Out, each gets its own step later:**

- IPv6. Everything is reached over IPv4

## How it tells where the problem is

Packets pass the places in order: router, then provider, then game server. A problem near you shows up in everything behind it.

| Router | Internet | Game server | Looks like |
|---|---|---|---|
| good | good | good | Nothing's wrong |
| **bad** | **bad** | **bad** | Your home network: WiFi, cable or router |
| good | **bad** | **bad** | Your provider, or another device using up the line |
| good | good | **bad** | The way to this game server, or the server |
| no answer | **bad** | **bad** | Your home network or your provider |
| **bad** | good | good | Nothing's wrong. The router is only slow to answer pings |

The last row matters. Routers answer pings when they have time, so a slow answer from the router alone doesn't mean slow traffic. **A box only gets the blame if everything behind it is bad too.**

Two answers can't be blamed at all:

- **Never answered.** Some routers and game servers ignore pings. The box says "Doesn't answer pings" and is left out.
- **Not measured.** The computer slept, or CrayonKat was closed. That's a gap, not a loss.

It's a good guess, not proof, so the page says "looks like".

### Good, unstable, bad

Worked out from the last 30 pings, so 30 seconds:

| | Lost | Jitter |
|---|---|---|
| Good | 0 or 1 | under 12 ms |
| Unstable | 2 or 3 | 12 ms or more |
| Bad | 4 or more | 60 ms or more |

**Jitter** is how much the ping changes from one to the next, on average. A steady 80 ms plays better than one that jumps between 20 and 90.

One lost ping out of 30 is already 3%. A limit in percent would turn the box yellow for every single one, so the limits are counts. A new state has to last 5 seconds before the headline changes, or it would flicker.

These limits are a starting point. They get checked against real matches before a release.

## Decisions

### ICMP ping, not TCP

| Option | For | Against |
|---|---|---|
| **ICMP echo ("ping")** | Routers and game servers answer it, one tiny packet each way | Needs system calls, and Linux may not allow it |
| TCP connect | Plain Go, works everywhere | Most routers and game servers have no open TCP port. Every measurement opens a new connection |
| UDP to the game's port | The way the game itself talks | Every game speaks its own protocol, and unknown packets look like an attack |

**Windows:** `IcmpSendEcho2` from `iphlpapi.dll`. It needs no admin rights and no C compiler. Each place gets its own goroutine and its own handle, and the call simply waits for the answer. The version with callbacks needs a special kind of thread that Go doesn't offer.

**Linux and macOS:** an ICMP socket without root, through `golang.org/x/net/icmp`, which is already a dependency. Linux only allows it for the groups in `net.ipv4.ping_group_range`. If it's not allowed, the page says so and shows the setting. Docker still has to be tried.

Windows comes first, that's where the games are.

### Our own clock

Windows reports the ping in whole milliseconds, so a router at 0.9 ms shows up as 0. Measuring around the call is better, but Go's clock isn't good enough either: on the test laptop it moved in steps of 0.4 to 1.7 ms. So the ping code reads Windows' precise counter (`QueryPerformanceCounter`).

Our own time has one weakness: it includes the wait until CrayonKat gets a processor again, and a game can keep all of them busy. With every core at full load, that added up to 3 ms, which would look like jitter that isn't there. Windows' number doesn't have that problem. So ours is used, but never more than 1 ms above Windows'.

Measured on a Windows 11 laptop on a cable, without admin rights, one ping a second for 25 seconds:

| Place | Lowest | Middle | Highest | Lost |
|---|---|---|---|---|
| Router | 0.88 ms | 2.23 ms | 5.36 ms | 0 of 25 |
| 1.1.1.1 | 24.17 ms | 24.91 ms | 27.24 ms | 0 of 25 |
| 8.8.8.8 | 26.05 ms | 26.77 ms | 28.02 ms | 0 of 25 |

### Its own loop, not the scheduler

The [scheduler](002-scheduler.md) spreads thousands of sites over a pool of workers, with 10 seconds as the shortest interval. Here it's a handful of places, once a second, and an exact rhythm matters because jitter is calculated from it.

- **One second apart, one second to answer.** A later answer counts as lost, because for a game it's useless. Windows counts this time in half-second steps and gives up after 0.8 to 1.0 seconds. So there's never more than one ping per place on its way.
- **The places are spread over the second,** so they don't leave as a burst.
- **A missed second isn't made up.** After sleep, the loop goes on with the current second and marks the rest as not measured.

### Which places

- **Router:** the gateway of the network the internet traffic uses. Looked up again every 10 seconds, because laptops change networks. With a VPN tunnel like the Cloudflare 1.1.1.1 app's (not dial-up or PPPoE, which are the connection itself), it's the router the tunnel runs over, the way Windows would pick it, lowest metric first. Over a connection this computer dials itself, like PPPoE, there's none to measure. When the WiFi or cable under it is gone, it's no network, as without a tunnel. Turning the tunnel on or off counts as another network, because the way to everything behind the router changes. A tunnel can name a router of its own, Cloudflare's says 192.0.2.1. That one only exists inside the tunnel and never answers, so it's skipped. Only a VPN that acts like a network card (TAP) and names a router shows that one, because a Hyper-V switch looks the same. One that blocks the home network refuses every ping to the router at once while the internet answers through it: those pings aren't counted, and the box shows none.
- **Internet:** 1.1.1.1, and 8.8.8.8 if that one stops answering. After 3 lost pings in a row the second is asked. If it answers, the first gets one more try. If that's lost too, the first has the problem and not your connection, so its lost pings don't count. It stays with the second until that one stops too: the two are a few milliseconds apart, so every switch adds jitter.
- **Game server:** one the player adds, or the one for the game that starts. Until then there's no third box, and nothing is sent to one.

The internet box names the VPN and the DNS service. The VPN is found by its adapter's name. The DNS comes from the servers set on that adapter, compared with the addresses of the big public services. Both only read Windows' settings and are looked up together with the router, in about 5 ms. A DNS set in the router or the browser can't be seen, so with the router's address it says "Your router". DNS never gets blamed, because it doesn't change the ping.

### The server list

You add servers from a list that comes with CrayonKat: 384 of them, for 20 games. Nothing can be typed in, so a wrong address can't end up in there, and every entry is known to answer pings.

| Game | What gets pinged | Where the address comes from |
|---|---|---|
| CS2, Deadlock, Dota 2, TF2 | Valve's entry point in that city | Valve's public list for each game, no key needed |
| Fortnite | Epic's own test server for the region | A name lookup |
| All others | Another server in or near the same city, from Amazon or Valve | A name lookup, or Valve's list |

None of these is the match server itself. The page names Valve's and Epic's, and for the others it says where the ping goes, like "Ping to Mumbai". Pings are green under 70 ms, yellow under 120 and red above, the limits of Test a game. Jitter has its own, 12 and 60 ms, the ones for Unstable and Bad. Every ms on the page and in the checkup gets its color from the number as it's written, so 69.6 is yellow because it says 70. The green is a soft one: lime is only for the main buttons on this page.

**Valorant is a stand-in.** Riot's servers can't be pinged from outside. Its [wiki](https://wiki.playvalorant.com/en-us/VALORANT) names the cities they're in, 28 in all. For 23 of them there's another server in the same city, or in the same country for Mexico and Dubai, that answers. That shows how good the way to the city is. It must never be used to say that Valorant is down. Bahrain, Bogotá, Istanbul, Manila and Miami are missing, because nothing there answered or nobody publishes an address.

**Call of Duty is a stand-in too, and a weaker one.** Activision doesn't publish where its servers are. The cities are from a [list](https://mp1st.com/news/call-of-duty-modern-warfare-3-dedicated-servers-lists-and-locations-revealed) by NetDuma, a router maker, for Modern Warfare 3 in October 2023. Nobody confirmed them for the newer games. 21 of its 26 cities are in; for Bahrain, Miami, Moscow, Riyadh and Salt Lake City there's no server to ping.

**Four more stand-ins since 2026-12-22:**

| Game | Where the cities are from | Left out, nothing near them answers |
|---|---|---|
| Marvel Rivals | The [game's own guide](https://www.marvelrivals.com/m/guide/) | Dammam |
| Rainbow Six Siege | The regions in the game's settings file, as a [guide](https://gameriv.com/how-to-change-datacentres-in-rainbow-six-siege-steel-wave/) lists them, plus Dubai and Tokyo from players' posts on Steam. They're names of Microsoft's data centers, and Microsoft says where those are | Iowa |
| PUBG | A [map by NetDuma](https://netduma.com/blog/PUBG-server-locations), April 2026 | Tallinn |
| The Finals | A [map by NetDuma](https://netduma.com/blog/the-finals-server-locations), December 2025 | Bahrain, Brussels, Omaha, Savannah |

Rivals is as good as Valorant. Siege's list is from 2024 or older, so newer regions may be missing. PUBG and The Finals are as weak as Call of Duty: a router maker measured them, and the publishers say nothing. A few names are the nearest place that answers: Hong Kong for Shenzhen, Johannesburg for Pretoria, Oregon for Portland, Virginia for Washington and Baltimore, N. California for San Francisco, UAE for Abu Dhabi, and Dallas behind Siege's Texas.

**Ten more games since 2026-12-24.** Dota 2 has Valve's own servers in the same 30 cities as Deadlock. The other nine are stand-ins:

| Game | Where the cities are from | Left out, nothing near them answers |
|---|---|---|
| EA FC | [EA's own list](https://help.ea.com/en/articles/ea-sports-fc/game-data-centers-fc/), August 2026 | Dammam, Des Moines, Istanbul, Lagos, Manama, Miami |
| League of Legends | Its [wiki](https://wiki.leagueoflegends.com/en-us/Servers), August 2026 | Bahrain, Ho Chi Minh City, Istanbul, Miami |
| Overwatch | Players' lists on [Blizzard's forum](https://us.forums.blizzard.com/en/overwatch/t/information-about-the-global-play-server-selection/618941) and [pingaim](https://pingaim.com/games/overwatch-2/servers/) | |
| Rocket League | A [list](https://github.com/NathanKirby/RocketLeagueServerPing) made from the addresses in the game's own log | Doha |
| Escape from Tarkov | The launcher's list, copied by a [guide](https://nospike.gg/guides/tarkov-server-locations), October 2026 | Several, see the guide |
| Apex Legends | Only the cities that both [NetDuma](https://netduma.com/blog/apex-legends-server-locations) and [gameserverping](https://gameserverping.net/games-server-status/apex-legends-server-status/) have | |
| Delta Force | A [map by NetDuma](https://netduma.com/blog/delta-force-server-locations), February 2026. The game's shorter list agrees with it | Riyadh |
| Battlefield 6 | A [map by NetDuma](https://netduma.com/blog/battlefield-6-server-locations), May 2026 | Bahrain |
| ARC Raiders | A [map by NetDuma](https://netduma.com/blog/arc-raiders-server-locations) from the test before the release | Brussels, Columbia, Dammam, Omaha |

EA FC is the best of them, because the maker says it. Battlefield 6 and ARC Raiders are the weakest: one source each, and ARC's is older than the game. League's server in Stockholm is the one for Russia. EA FC has no year in its name, because the list is for the whole series and a new game comes every autumn.

- **Only what the publisher gives out,** or else a list that says where it's from. A ping to a guessed address is worse than none. Checked in December 2026.
- **Valve's games share their servers** at the moment, so the picker and the test ping each address once and use the answer for all of them.
- **Addresses change,** so they're looked up again after 12 hours and kept on disk. If that fails, the old ones stay in use. Only public IPv4 addresses are accepted.
- **Never two pings to one address at the same time.** One of them gets lost then, seen on Windows 11, and it looks like a bad connection. It happened when Test a game asked a server that was being watched. Now the second one waits and takes the first one's answer.
- **Up to 8 at once.** One of them is picked: it's the third box and decides the headline. The others only have a row in the table.
- **The picker is grouped by game.** A click on a game opens its servers, the lowest ping first. For that every address is asked once, 8 at a time, and only when the picker is opened.

### The outage log

Every time the internet was gone, with the start, the length and where it looked to be, and a sum for each month. For the call to the provider. It uses the pings to the internet box that run anyway.

- **5 lost pings in a row** make an outage. If only Cloudflare stops, Google is asked after 3. 3 answers in a row end it, so a line that flickers is one outage and not ten.
- **Then it tries a normal connection,** before it counts and once a minute after that. Some offices, hotels and VPNs block pings while everything else works. That would be a day-long outage in the log, and wrong. If the connection works, the next pings decide: answered, and it was a short outage that just ended. Still silent, and this network blocks pings. When pings get blocked right after a real outage, its end can be a minute late.
- **30 seconds after a start or sleep,** until the first answer. WiFi needs a moment then. The price: a short outage right after waking up isn't logged.
- **Who it was** is decided by most of the silent seconds. The router answered: the provider. It didn't: the router or WiFi. The ping couldn't even leave: this PC, and that doesn't count in the sum. A router that never answers pings: one of the two, nobody can tell.
- **Saved when it starts, then once a minute, then when it ends.** A power cut in the middle loses a minute at most. An end nobody saw (sleep, Stop, a power cut) is shown as "at least 3 min".
- **Kept for a year,** in the table `net_outages`. There are few of them.

It only knows about the time CrayonKat was measuring, and the page says so.

### What Riot says

Valorant's servers can't be asked, so the third box can look good while Valorant is down. If you added a Valorant server, the page also shows what Riot itself says about your region: the title, its text and since when. Nothing to say means no box.

- **It's the file behind Riot's status page.** It needs no key. The official way needs one from Riot, and a key can't be put into an open-source program. The price: nobody promises that this file stays the way it is.
- **If it can't be read, nothing is shown,** and one line goes to the log. The page never says that all is fine, because it can't know that.
- **Riot's words, not ours.** It doesn't change the headline or the boxes, those are only about what was measured.
- **One city down** is only shown to people who added that city. If the text names one CrayonKat doesn't know, everybody in the region sees it. Riot has had Dubai in its list since March.
- **Asked every 5 minutes, and only while the page is open.** Not while the window is minimized. Behind a full-screen game it can go on, that's one small file. Something older than 15 minutes isn't shown.

### Which game runs

Most people will never add a server by hand. So when a game from the list starts, its server is picked, and added if there's none yet.

- **Only the names of running programs,** every 5 seconds. It's the list the Task Manager shows. No process is opened and no memory is read, so there's nothing an anti-cheat could mind. One look takes about 3 ms.
- **Which server:** the picked one if it's for this game, or the one picked last time, or the nearest in the list. If the list has none, all servers of the game get one ping and the fastest is added.
- **A click wins.** Pick another server while playing, and it stays until the next game starts.
- **Two games open:** the one that started last counts. When it's closed, it's the other one again.
- **Taken off means off.** Remove the last server of a game and it isn't added again, until you add one by hand.
- **A switch turns all of it off.** It's on at first, because the Start page says what it does before anything runs.
- **`hl2.exe` isn't in it.** The old TF2 has that name, and so do dozens of other games. `Discovery.exe` is, although it's a common word: that's The Finals. The names of the newer games are from forums and guides, and from the list Discord uses for the ten of December 24. Nobody has tried them with the game running yet. League of Legends counts as running while its client is open, not only in a match. Each match is a program of its own, and Net Fusion has to be off before that one starts.

**Games you played** lists each time a game was open: how long, the average and the worst ping, loss and spikes. It says session and not match, because from outside nobody can tell when a match starts.

- **Gone twice in a row ends it,** so one missed look doesn't cut it in two. Sleep and Stop end it too.
- **Another server starts another session.** Numbers of two servers mixed together say nothing about either.
- **Under a minute isn't saved.** That's a crash at the start or a wrong click.
- **Summed up as the pings come in,** because memory only has the last 10 minutes. Saved once a minute in `net_games`, kept for a year.
- **What the spikes look like** stands under each one: your WiFi, your router or cable, your provider, or the way to the server. See below.
- **For a game with stand-ins** it's the ping to the stand-in, like everywhere else on the page. And nobody checks that the match really runs in the city that's picked.

### What a spike looks like

The same comparison as for the headline, but only for the seconds of one spike.

| Router | Internet | Looks like |
|---|---|---|
| slow | slow | Your WiFi, or your router or cable when it's plugged in |
| fine | slow | Your provider |
| ignores pings | slow | Your home or your provider |
| any | fine | The way to the server |

- **Slow** is 25 ms over that place's own usual ping, or lost, for at least half of the spike. For the server it's 50. With the same limit, a spike of 52 ms at the server and 49 at the router would blame the wrong one.
- **Too short to tell** is its own answer. The pings of a second leave at different moments, so a spike of a single ping can miss the other two by chance. A place only counts as fine after two good pings during the spike.
- **One second before and after count too, but only slow ones,** for the same reason.
- **WiFi or cable is remembered from when the spike started.** Someone who plugs in a cable during a match wants to see that the spikes before it were the WiFi.
- **No extra pings.** It uses the ones that are sent anyway.
- **It can't see why** the WiFi was slow. A download at home, a neighbor's router and a thick wall look the same.

### Detours

Sometimes a provider sends the traffic to a near city the long way around. The way to the picked server is checked with a button, when a game starts, and again after new spikes, at most every 10 minutes.

**How it knows:** it compares the server with up to 3 others in the same city. The distance is the same, so if one is a lot faster, there's a shorter way. Nobody has to know where the player lives. From India in December 2026:

| City | Pings | |
|---|---|---|
| Mumbai, Singapore, London, Paris, Tokyo | 1 to 12 ms apart | normal |
| São Paulo, Virginia, Stockholm | 20 to 38 ms apart, 10 to 11% | normal that far away |
| Dubai | 64 and 138 ms | detour |
| Sydney | 150 and 258 ms | detour |
| Seoul | 123 and 159 ms | detour |

- **A detour is 25 ms and 20% slower,** both. One of the two alone would also flag the second row.
- **Not by comparing routers.** Providers spread the traffic over several routers side by side, so the addresses change all the time on the same way.
- **It doesn't name the cities on the way.** Most routers inside a provider have no name and a private address. The page shows the addresses and pings, and a button copies them as a text for the provider. The addresses at home aren't in it.
- **Whose router it is, is a guess from the address.** 192.168 right after the first router is mostly a second router at home, any other private one is mostly the provider's (some use 192.168 too), and a public one can be anybody's, so it only says "Internet". With a VPN, the first ones are the VPN's. Then the page doesn't suggest to write to the provider, who can't change that route.
- **"Can't tell" is an answer.** Many cities only have one server in the list.
- **The trace must not disturb the normal pings.** Packets that get to the server while a normal ping is on its way took away 10 to 12 of 60 answers in a test. So the distance is found first, with one packet at a time, in the longest gap between the normal pings, halving the range each time. A lost answer would make it too far, so one router less is tried at the end. Then only the routers before the server are asked, 10 at a time. After that, 0 of 43 were lost.
- **It costs** about 70 small packets in about 10 seconds. If a test is running or the list changes in the middle, it's tried again.
- **Two programs that ping the same server at the same moment** still take answers from each other. Two copies of CrayonKat do that too.

### On the status page

Each server has a switch that puts it on the status page. It's off at first: that page can be public, and which games you play is your business.

- **It becomes a normal monitor,** with the target `game://cs2-bom2`. So history, uptime and alerts work without anything new, and it runs while the Connection page is stopped.
- **Up to 4 pings per check.** The first answer ends it. A server is only down after four silent ones, spread over two of its addresses if it has them.
- **A stand-in is never down.** For Valorant, PUBG and the others a silent server means UNKNOWN, because it belongs to someone else. Without this, trouble at Amazon would be announced as "Valorant is down".
- **No internet is still no internet.** The same check as for sites runs after a silent one, so a dead WiFi doesn't look like a dead game server.
- **Blocked pings aren't an outage either.** The check for sites opens TCP connections, which work on a network that drops pings. So after four silent pings, Cloudflare and Google get one too. If they stay silent as well, the result is UNKNOWN.
- **A server that leaves our list** turns UNKNOWN. The monitors file still loads.

### Test a game

A button that answers "how would it play right now?" for one game, without adding anything.

1. One ping to every server of the game, 8 at a time.
2. The ones that stay silent get a second ping. After that, 20 pings go to each of the 8 nearest, two a second. One ping shows how far away a server is, but jitter and loss only show up over many.

| | Average ping | Lost of 20 | Jitter |
|---|---|---|---|
| Smooth | under 70 ms | 0 or 1 | under 12 ms |
| Playable | under 120 ms | 2 or 3 | under 60 ms |
| Laggy | 120 ms or more | 4 or more | 60 ms or more |

The worst of the three decides. Loss and jitter use the same limits as the boxes, the ping limits are a starting point like those.

It takes 10 to 15 seconds. The second round is at most 16 pings a second, about 7.7 kbit/s in each direction. The test says nothing about the frame rate, and the window says so. If the router or the provider has trouble at that moment, the result says that too, because then every server looks worse than it is.

### The checkup

A section in the settings, with a button that looks at the whole connection once, from near to far, and says what to do about each problem. The boxes show that something is wrong, this is for finding out what.

| Part | How | A problem is |
|---|---|---|
| Cable or WiFi | the speed Windows reports for it | a cable at 100 Mbps or less, WiFi under 50 |
| Router and internet | 20 pings each | the same limits as the boxes |
| DNS | 5 well-known names, the time in the middle | over 100 ms, and 30 ms slower than Cloudflare's |
| Busy line | the ping while downloading and uploading | grade C or worse |

**The busy line** is the test for bufferbloat. A router lets packets queue up when the line is full, and a game's packets wait behind a download. The grade is how much the ping goes up in the worse direction:

| A | B | C | D | F |
|---|---|---|---|---|
| under 30 ms | under 60 | under 200 | under 400 | 400 or more |

- **It uses the ping in the middle,** not the average. A lost ping counts as 2 seconds: left out, a line so full that it drops packets would look better than a slow one.
- **The first 1.5 seconds don't count.** TCP starts slowly and needs a moment to fill the line.
- **It takes data,** 16 seconds at full speed and at most 1 GB. So there's a switch for it, and the window says how much. On a very fast line it ends early.
- **The data comes from Cloudflare,** from the servers behind its own speed test. They need no key today, but nobody promised that to other programs. If they refuse, the row says "Not tested".
- **Not on a line that loses pings without traffic already,** 4 of 20 or more. A grade would say nothing then.
- **The normal pings pause meanwhile,** about 22 seconds. The chart shows a gap and not a spike we made ourselves. Monitors keep running and can look slower for a moment.
- **Never by itself.** Nothing starts it but the button.

After the first time, each row also shows the last value if it changed. So you can move the router and see if it helped.

Not in it yet: the WiFi signal and channel (Windows wants the location permission for some of that), and the route.

### The provider's name

The internet box can show who your provider is. Off until you click it. It asks Cloudflare for your public address, and then Team Cymru's list of networks who that belongs to. The second question goes through Cloudflare's DNS and leaves out the last part of the address. It's asked again every 10 minutes while the page is open, and when the router changes. With a VPN it's the VPN's provider.

### Off until you press Start

The loop sends a packet to Cloudflare or Google every second, for as long as CrayonKat runs. Nobody should find that out by accident, least of all on a server that only watches websites. The Connection page explains it and has a Start button. After that it's remembered, and starts together with CrayonKat until you turn it off.

### Never public

The page shows your home network, so it's under `/admin`, which only opens on the computer CrayonKat runs on. It's the first entry in the sidebar.

While it's open, the page asks for new numbers once a second, and stops when it's hidden. A connection held open (server-sent events) would save a few requests, but it needs its own handling for reconnects and shutdown, for one viewer on the same machine.

## What gets saved

The last 10 minutes stay in memory, second by second. The database gets one save a minute:

```sql
-- A router, an internet host or a game server that was measured.
CREATE TABLE net_places (
    id      INTEGER PRIMARY KEY,
    name    TEXT NOT NULL UNIQUE  -- 'router', 'internet' or the ID of a game server
) STRICT;

-- One minute of one place, summed up.
CREATE TABLE net_minutes (
    place_id  INTEGER NOT NULL REFERENCES net_places(id),
    minute    INTEGER NOT NULL,  -- start of the minute in UTC, Unix seconds
    sent      INTEGER NOT NULL,  -- fewer than 60 if part of it wasn't measured
    lost      INTEGER NOT NULL,
    avg_us    INTEGER,           -- NULL if nothing came back
    worst_us  INTEGER,
    jitter_us INTEGER,
    PRIMARY KEY (place_id, minute)
) STRICT, WITHOUT ROWID;

-- The same minute second by second, kept for a short time.
CREATE TABLE net_seconds (
    place_id INTEGER NOT NULL REFERENCES net_places(id),
    minute   INTEGER NOT NULL,
    pings    BLOB NOT NULL,      -- 60 numbers of 2 bytes, in tenths of a millisecond
    PRIMARY KEY (place_id, minute)
) STRICT, WITHOUT ROWID;
```

The address isn't saved. A game server that moves to a new one is still the same place, and its chart goes on.

Three of the 2-byte numbers have a meaning of their own: lost, not measured, and no network at all.

**Why keep the seconds?** Because what counts as a spike isn't decided yet. With only sums, a better rule later couldn't be used on old data. Packed into one value per minute, they cost little. The price: SQL can't look inside, so Go has to unpack them.

| What | Kept for | Rows | Size |
|---|---|---|---|
| Seconds | 7 days | 30,240 | 3.6 MB of pings |
| Minutes | 90 days | 388,800 | 27 MB with the seconds |

For three places around the clock, measured with a file full of made-up pings. A minute isn't in the file until it's over, so a crash loses up to a minute.

The one goroutine that already writes the database ([006](006-history.md)) does this too. If the disk doesn't work, up to 1,000 changes wait. After that minutes are dropped and counted in the log. The ping loop never waits for the disk.

Stop, taking off a server and another WiFi all forget what's in memory, so the minute that's running is saved right before. Sleep and a clock that was changed do the same. Started again in the same minute, the second part is added to the first.

### The chart

One place at a time: the router, the internet or a game server, the picked one at first. The list to pick from is our own and not a `<select>`, because that one can't show logos, pings or an animation. The keyboard works the same: arrows, Enter, Escape and the first letters of a name. 10 minutes come from memory with a point per second, 24 hours and 30 days from the minutes, with a point per 10 minutes and per 4 hours.

- **Long points show the average and the worst ping.** An average alone hides every spike.
- **A spike** is more than 50 ms over the usual ping, and usual is the one in the middle (the median). An average would be pulled up by the spikes it should find.
- **Red** means at least 1% lost in that part. One lost ping in 10 minutes is normal, and the numbers under the mouse still say it.
- **A gap** means nobody measured, like at night. It's never drawn as 0 or as a loss.

### Best time to play

From the same minutes: the day in six parts of four hours, over the last 30 days, for the picked server. No extra pings.

- **The lowest usual ping wins.** Within 2 ms nobody feels a difference, so there the fewest bad days decide. Less than 10 points apart is chance, and then it's the later time. Otherwise one bad day would send people to the middle of the night. The worst time is the same rule turned around, and one that never answers is always the worst.
- **A bad day** has a spike or at least 1% lost pings at that time, the limits of the chart.
- **"2 of 20" and not "2".** The PC isn't on all the time. Two bad evenings of 20 are better than two bad mornings of 3. Less than half an hour on a day doesn't count.
- **Nothing is said too early.** Two parts of the day need 5 days each. Until then it says "Not enough yet".
- **Sorted by the clock on the wall.** The database has UTC, and India is half an hour off from it. So it reads parts of 15 minutes, which fits every time zone, and Go sorts them.
- **The lowest is a whole minute,** because the sums don't have the lowest single ping. The page says so.

### Own layout

People drag a card by the grip on its top edge, right on the page, above, below or next to another one. "Reset layout" brings back the usual order.

- **No edit mode.** At first "Edit layout" turned every card into a low tile so all of them fit on the screen. That was one step too many: now the cards stay full size and the page scrolls by itself near the edges of the window.

- **Rows of one or two cards.** Three would be too narrow for the chart and the lists. The cards look at their own width, not the window's, so half a row looks like a small window.
- **Saved by CrayonKat, next to the menu pins.** The app window and a browser show the same, and the page arrives in the right order instead of jumping there.
- **A list that's read gets cleaned.** Unknown cards go, doubles go, missing ones come last. A file from another version can't hide a card.
- **Reset saves nothing** instead of the usual order. If that changes in a later version, people who never moved a card get the new one.
- **The width is a share of the row, the limit is in pixels.** "chart:62.5,best" gives the chart 62.5%, so a layout fits every window. No card gets under 340 pixels, because the text needs the same room everywhere. The browser tests check every card at that width.
- **Pairs below each other share their split.** They stand in two columns then, and each card starts right under the one above it. With a split for every row, the shorter card of two would leave a hole.
- **"chart:50" without a second card** has the whole row only because nobody is next to it. The next card like that joins it, so taking a pair apart doesn't leave two long strips.
- **A preview always starts from the layout before the drag.** If each one built on the last, every card that was passed would end up somewhere else.
- **The height isn't changed.** It's always what's in the card. More would be empty, less would cut something off.
- **Dragging only changes order and width.** The elements stay where they are in the document until the card is dropped, because the browser lets go of an element that's taken out while it's held.
- **The arrow keys do the same,** for people who can't or don't want to drag.
- **The headline and a message from Riot stay on top.** They're what someone opens the page for.

## Effect while playing

A tool that looks for lag must not cause any.

- **Network:** one packet a second for each place, 60 bytes each. With one game server that's about 1.4 kbit/s in each direction, with the most you can add (8) about 4.8.
- **CPU:** the test above used about 16 ms in 26 seconds with four places, which is the smallest step Windows counts in.
- **Disk:** one small save a minute.
- **The game:** never touched. CrayonKat sees its name in the list of running programs. It doesn't open its process, read its memory or look at its traffic.

**Before this ships:** the ping to the game server and the frame times of a real match, with CrayonKat off and on. If there's a difference, it doesn't ship.

## Testing

- **The blame table:** a pure function, with a test for every row above, for boxes that never answer and for gaps.
- **The numbers:** jitter, loss and the limits, with lost pings and gaps in between. A gap must never count as a loss.
- **The loop:** with a fake ping and a fake clock. Slow answers, sleep, a router that changes, and stopping while pings are on their way.
- **The switch to 8.8.8.8:** the first stops, both stop, the first comes back.
- **Saving:** a real SQLite file. Minutes match their seconds, the cleanup keeps what it should, an older database is upgraded with its data intact.
- **Windows:** a real ping to `127.0.0.1`, which CI can run too.
- **Strangers** get a 403 for the page and its numbers.

## Tasks

1. ✅ The ping on Windows, with the precise clock.
2. ✅ Numbers and blame as pure functions.
3. ✅ The loop, the three places, Start and Stop.
4. ✅ The page with the three boxes and the headline.
5. ✅ Saving, cleanup and the chart.
6. ✅ The server list, the picker and Test a game.
7. ✅ Noticing which game runs, and a record of each session.
8. ✅ Best time to play.
9. ✅ What the spikes look like.
10. ✅ Detours.
11. ✅ Own layout.
12. Linux, macOS and Docker.
13. The measurement during a real match.

## Risks

- **A provider can treat pings differently from game traffic.** Then the boxes are too good or too bad. The page can't notice that.
- **1.1.1.1 and 8.8.8.8 are close to most people.** A provider with a bad line to other countries still looks good in the internet box, and the game server gets the blame.
- **Another device at home** that downloads looks like a provider problem. That's why the page names both.
- **A minimized window** must keep measuring. The loop is in the program and not in the page, so it should. It gets tested, because Windows slows down programs in the background.
- **Valve or Epic can change or close what we ask.** The last known addresses keep working until the servers move.
