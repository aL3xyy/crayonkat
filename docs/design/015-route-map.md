# 015 — Route map

Status: Built, except saying what changed on a route (task 6) · Windows only

## Problem

The detour check says that a route is longer than it has to be, but not where it goes. Its table of addresses means little to most people. A map can show it at a glance: the traffic to Dubai goes through Singapore first.

A map also looks exact. If it puts a router in the wrong city, people believe it, and may complain to their provider about something that isn't true.

## Rule

The map shows what was measured. What CrayonKat concludes from it is said in words like "most likely". What nobody can know is called unknown, and never guessed.

| Measured | Concluded | Unknown |
|---|---|---|
| Ping to the server, and how many got lost | The route takes a detour | Where a router is that no source knows |
| Which routers answered, in which order, how fast | A router is in a city, with a confidence | Whether a silent router has a problem |
| | | The way back, which can be another one |

## What it shows

A card on the Connection page. The detour check had its own card at first. Both had the same button and the same result, so now it's part of the map, with the text to copy for the provider.

- **You and the picked server,** joined by a line, with the live ping. A light travels along it. It's slower than the real traffic, or nobody could see it, and a higher ping takes longer.
- **Every router as a dot,** in the right order. Only those with a known place have a label and are at that place. A full dot is confirmed, a half filled one is estimated. The others are spread along the line, and the card says that their position isn't real. One that didn't answer is smaller and grey. A click on a dot shows the evidence.
- **Both routes when there's a detour:** the one to the game server, and the one to the faster server in the same city.
- **The last 5 games with a detour,** in a list below the map. Each one opens with all its steps, and can be put on the map again.
- **The flag of each country,** as a picture from circle-flags (MIT). Windows has no flags in its fonts.
- **The confidence in a color:** green, yellow or red, always with the word next to it.
- **All steps as a list,** closed at first. A router that didn't answer says "No response". That's normal, and the page doesn't call it a problem.

## Where things are

- **You.** Cloudflare's speed test sends the city of the address that asks, and CrayonKat uses that. Cloudflare gets a ping every second anyway, so nobody new learns anything. It can be a city nearby, so the map says "near", and a click on the map corrects it. With a VPN it isn't looked up. The first version only had the click. The first person who tried it saw an empty map and thought it was broken.
- **The game server.** A table with the position of each city in the server list. A test checks that none is missing. Some entries are only a region, like "Europe" or "NA West". They get an area without a point, and no distance.
- **Routers.** From several sources, see the next part.

## Where a router is

No source is right all the time, so each one is only evidence.

| Source | What it's good for | Where it's wrong |
|---|---|---|
| Its name in DNS | Many big networks put the city in it | Names can be old, and most routers have none |
| RIPE NCC's IPmap | It pings routers from many places. If one of them gets an answer in 2 ms, the router is close to it | It doesn't know all of them, and sometimes it only read the name too |
| Pings from other cities (Globalping) | The closest thing to proof: a reply in 1.5 ms means that the router is within 150 km | Some routers ignore them, and a computer can be somewhere else than it says |
| The player's own ping | Rules cities out | It can't say where something is |
| The router before and after | Two with the same ping are most likely close to each other | Only a hint |
| Who the address belongs to (Team Cymru) | Shows whose network it is | Nothing about the place: a company can register the addresses of all its routers in one country |

On 21 public routers of real routes (2026-12-24), names gave 3 clear cities and IPmap 9 or 10. All of them fit the ping.

**No database for all addresses.** One was in here first, ipinfo.io, for the routers IPmap doesn't know. Its terms don't allow the data "in a product or service that you sell or provide to others" without a contract, and CrayonKat is one, also for free. It was the weakest source anyway: most of these databases only know where a company is registered, and alone it never got more than low. The cost: a few more routers say "Location unknown".

**The ping only rules out.** Light in a cable needs about 1 ms for 100 km there and back, so a router that answers faster isn't there. A slow answer proves nothing: the line can be busy, the router can take its time, the way back can be another one, and inside an MPLS tunnel all routers can answer with the time to its end. All of that only makes a ping longer, so the rule holds. Without a place for the player nobody can check it, so then no router gets a city.

**The order counts too.** The way to the second city goes through the first, so the ping has to be enough for both and the way home. If it isn't, one of the two is wrong and the second one goes down to low.

| Confidence | When | On the map |
|---|---|---|
| High | Name and IPmap agree, and IPmap measured it. Or a reply within 3 ms to a computer in the city, and another source says the same | Full dot |
| Medium | One of them, or both from the same name, and the ping fits. IPmap only counts here if its own closest reply took at most 3 ms | Half filled dot |
| Low | Only from an IPmap reply slower than that, or next to a known one with the same ping (up to 2 ms apart) | Empty ring. The text above the map doesn't name the city |
| Low | They disagree, or the order doesn't fit | No place, only words in the list |
| Unknown | Nothing, or the ping rules it out | No place |

- **Pings from other cities come last,** from up to 5 cities the other sources named and the one of the server, 2 computers each. Only the fastest reply of a city counts, a slow one just took a longer way. It rules out every city that's too far for it, whatever the other sources say. If two replies can't both be true, none of them counts. Globalping allows 250 of these pings per hour without an account, and a route takes at most 100. They're sent by those computers, not by the player's PC.
- **A guess never leads to the next one.** Only a router right next to a known one can be "probably near" it. A silent one in between ends that.
- **A silent router gets nothing.** Neither an address nor a place.
- **It doesn't slow the check down.** The route shows first. The rest comes a moment later, in one question to IPmap for the whole route, and gives up after 8 seconds. Answers are kept for 30 days, so the same route asks nobody again. If a source fails, the others still count. It's asked again with the button, or an hour later when someone looks at the route. Only the router with the failure is, and pings that worked aren't sent again.

### Names

Many big networks put a city in it, like the exchanges of Equinix: `sgw.equinix.com` is Singapore. A small list in CrayonKat has the patterns. Those of Equinix, Cogent, Hurricane Electric, GTT, Level 3, Tata, Telstra and NTT were seen on real routes. Arelion, Zayo and PCCW are in it too, but none of their routers has been seen yet. A name that ends in a country doesn't place the router: the company is from there, and the router can be anywhere. The list of steps shows who runs it, or the end of the name if nobody knows, like `example.com.om`.

## Pings and loss

- **Three probes for each router** when someone presses the button. The page shows the fastest. Routers answer when they have time, so the slower ones say more about the router than about the way.
- **Loss is only shown for the game server.** It comes from the ping that's sent every second anyway. In 10 minutes that's 600, and a few extra probes could never say as much.
- **No loss for routers.** Many only answer a few such packets per second, or none. That says nothing about the traffic they pass on.
- **The checks that start by themselves** stay as small as today: no extra probes. More packets in a match aren't worth a nicer map.

## The last detours

A game with a detour saves its routers and the two pings, in the same row of the database as the game. The cities aren't saved. They're looked up when someone opens the page, so a game played with the page closed gets them too, and a better source later also counts for older games. The cost: they're worked out from where the player is now, not from where they were then.

The last 5 stay, also when 10 newer games without a detour pushed the game out of the list of games.

## What starts a check

- **A game that starts,** and new spikes after that, with the page open or not.
- **A server that's shown for the first time.** The page starts that one, up to 3 times if another test is in the way. It waits while a game runs or another program is in front, and it's as small as the one for a game.
- **The button.** Only that one sends the extra probes.

## Remembering routes

The last routes to each server are kept, so the page can say what changed: "Since 20 December, your traffic goes through Singapore. Your ping is 70 ms higher."

- **Only places count, not addresses.** Providers spread the traffic over routers side by side. The addresses change all the time on the same way, and each time would look like a new route.
- **A place that's gone isn't a change** if the router just didn't answer. There has to be a new place, twice in a row.
- **A new route isn't a problem by itself.** The page says that it changed, and says it got slower only if the ping did.

## Privacy

- **Routers are looked up when a route is on the page,** each one once in 30 days, and only the ones with a public address. First it was only after the button. But a game starts a check by itself, and then the map said that there's a detour and not where, though the answer was one question away. The DNS server, RIPE NCC and Globalping learn which routers are on the way, and Cloudflare and Team Cymru the first three parts of their addresses: Team Cymru answers over DNS, and Cloudflare passes the question on. RIPE NCC, Globalping and Cloudflare also see the player's own address, like any website. What Globalping measures is public for up to six months, with the router's address but not with the player's (checked 2026-12-25). Globalping gets the city of the game server as one of those to ping from. The address of the game server and the place on the map aren't in any question. The installer page about going online and the usage guide say so.
- **The answers stay on the PC,** in `crayonkat-routers.json`.
- **The outline of the world is part of CrayonKat.** No map service is asked. It has land and no borders, because some of them are disputed and a ping doesn't need them.

## What it costs

- The outline is about 170 KB, 60 KB compressed. The page loads it when the card comes into view, not with everything else.
- The lights stop when another program is in front, when the card isn't in view, and when animations are off.
- With the map in view and the lights moving, the page takes about 6% of one CPU core more than without them (Edge, one Windows 11 PC, 2026-12-24). It was about 11% at first: the rings around a city used the browser's own animation, which draws as often as the screen can, 200 times a second there. Now they move 30 times a second like everything else on the page.
- A match with the page open, compared to one without it, hasn't been measured yet.

## Other ways to trace, tried first

On one Windows 11 PC with one provider, without admin rights, 2026-12-24:

| Packet | Routers that could be seen | |
|---|---|---|
| ICMP echo, as today | 7 of 18 to Mumbai | Windows has a function for it that needs no admin rights |
| TCP connection | 0 | `TCP_FAIL_CONNECT_ON_ICMP_ERROR` was on, and even the router at home didn't show up. The server itself answered |
| UDP | 0 | An error from the same PC arrived, one from the router at home didn't |

This doesn't say that the routers ignore TCP and UDP. The replies may have reached the PC and not the program, for example because of the firewall. Only a recording with admin rights could tell.

So ICMP stays. TCP waits. UDP stays an experiment: worth another try on other PCs and with other providers, before anything is built on it. CrayonKat won't ask for admin rights for a map.

## What it can't do

- Show cities inside a provider that gives its routers no names. For many people the map will have two ends and nothing known in between.
- Show the way back.
- Show every way, if the provider uses several at once.

## Alternatives

- **A database file with the place of every address.** The free ones either stop at the country (MaxMind) or were often wrong about routers (DB-IP). The cost of having none: the map says "unknown" for routers any lookup site has a city for, and the first person who tried it trusted it less for that.
- **All of IPmap as a file.** Then nobody would learn the route, but it's 15 MB a day, and RIPE's terms don't clearly allow a program to fetch it for everyone. Their API is open for public use.
- **Placing routers by their ping.** The ping only says how far away one can be at most, in any direction.
- **Raw sockets.** They need admin rights, and Windows doesn't let them send TCP.

## Tasks

1. (done) Three probes in the trace, with the limits above. Tests with made up routers: silent ones and slow ones.
2. (done) Places: the cities of the server list, the patterns for names, and the check against the ping.
3. (done) The card with the real route, setting your place, the list of steps and the help. Browser tests for zooming, small windows and no animations.
4. (CPU done, match open) Measure the CPU use, and a match with and without the page open.
5. (done) Several sources for the place of a router, a confidence and the evidence for it.
6. Remembering routes, with the rules above.
