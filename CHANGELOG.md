# What's new

The points of a version show up in the update popup, so keep them short, in plain words and without formatting.

## v1.0.0

- This is the first stable version of CrayonKat. Thank you to everyone who used the beta
- Added release notes to Settings, so you can read what changed in each version
- Added a list of the open-source software in CrayonKat and its licenses, under Updates in Settings
- Added a message to the Dashboard when your history cannot be saved, with the reason
- Improved the Status page, which now loads faster for visitors with a slow connection
- Improved security: other websites can no longer read a Status page that is only open to your own computer
- Improved updates, which now keep a copy of your history if a new version does not start and the history cannot be restored
- Fixed settings that sometimes could not be saved while another program, such as an antivirus, was using the file
- Fixed the Status page, which stopped refreshing while an answer under Questions in Settings was left open
- Fixed alerts that could be sent after a single failed check when your internet had been interrupted before
- Fixed high memory use when the Status page is open to a network and receives many incomplete requests
- Fixed the page that follows an update, which could stop when the restart took longer

## v0.9.0

- Added a route map to the Connection page: it shows the path to your game server on a world map, with the cities your traffic goes through and the live ping
- Added how sure each location on the route map is, and the evidence for it when you select it
- Added a check that pings the routers on your way from other cities to verify where they are
- Added a second line on the map for the faster server when your traffic takes a detour
- Added the packet loss to your game server over the last 10 minutes
- Added automatic route checks: when a game starts, after new spikes in your ping, and when you select a server for the first time
- Added a list of your last 5 games with a detour, with the full route of each one, which you can show on the map again
- Added the flag of each country and colors for the confidence to the route
- Added arrows to reach all of your game servers above the map in a narrow window
- Improved the list of games you played, which now shows the last 5 and up to 10 with Show more. Older games are deleted
- Improved the detour check, which is now part of the route map instead of a card of its own

## v0.8.0

- Added servers for ten more games: Apex Legends, ARC Raiders, Battlefield 6, Delta Force, Dota 2, EA FC, Escape from Tarkov, League of Legends, Overwatch and Rocket League
- Added automatic detection for the new games, so CrayonKat adds the nearest server when you start one of them
- Added a Questions page to Settings, with answers to common questions and the reasons behind them, including how CrayonKat works alongside anti-cheat software
- Improved the details about a game server, which now explain why the ping in your game can be a few milliseconds higher or lower
- Added resizable cards on the Connection page: drag the side edge of a card to change its width, and the others make room
- Improved moving cards: a card dropped on one that shares a row now swaps places with it
- Improved the detour check on the Connection page, which now compares both pings side by side, explains the result and shows the full route in a clear table
- Reduced the processor usage of the open window while another program is in front, by pausing the animations
- Fixed the Wide layout, where a card could stretch when the one next to it got taller

## v0.7.0

- Added a Wide layout that uses the extra space in large windows, with a button at the top of every page and a setting under Appearance
- Added the current download and upload speed of your PC to the Connection page
- Added the option to hide the game server on the Connection page, or to change it from a menu
- Added a way to arrange the pages in the sidebar by dragging them, and the tabs at the top follow the same order
- Improved the Connection page, which now shows "under load" when your own download or upload is likely slowing the connection, instead of pointing to your provider

## v0.6.4

- Added switches to the menu of the icon next to the clock, for protection, DNS server, Net Fusion, connection monitoring and alerts
- Added a message that tells you whether a change to protection, DNS or Net Fusion from this menu worked
- Improved the texts throughout the app, which are now clearer and easier to understand

## v0.6.3

- Added the ping to your provider's own network, to show whether a delay starts there or further along the route
- Added who answers the internet ping, Cloudflare with its city or Google, with a link to switch between the two
- Added an explanation of why speed tests can show different results
- Added the model of your router and the name of your WiFi network, if they are available
- Added details about the selected game server, including who runs it and its IP address
- Improved the DNS page, which now shows when Cloudflare, Google or Quad9 answers your lookups
- Fixed the internet ping, which could stay with a different service after an outage

## v0.6.2

- Fixed the traffic modes with DNS over TLS and DNS over HTTPS, which turned themselves off after a few seconds
- Fixed the windows on the Connection page, which briefly appeared twice when opened

## v0.6.1

- Improved security, so other Windows accounts on the same PC can no longer open your Dashboard
- Fixed IPv6 traffic being able to bypass Cloudflare while a traffic mode is on
- Fixed the DNS page on networks that only support IPv6
- Improved the traffic modes, which now explain when they cannot start because the network has no IPv4

## v0.6.0

- Added ntfy as an alert channel, to receive alerts as push notifications on your phone
- Redesigned the Alerts page, where every channel now explains what it does and stays closed until you select it
- Improved the texts throughout the app to explain more clearly what each feature does
- Improved alert messages, which now describe the cause in plain words, such as "no answer in time"
- Corrected the information about looking up your provider's name, which also sends part of your IP address to Team Cymru
- Added a note on the DNS page about what can happen on WiFi you don't trust
- Improved startup, so monitoring continues even if the alert settings are damaged
- Improved updates, which now also restore your settings if a new version does not start
- Fixed two copies of CrayonKat being able to write to the same history

## v0.5.1

- Fixed the tray icon, which often did not open the window on a left click
- Added webhooks as an alert channel, to send alerts as JSON to any other service

## v0.5.0

- Added Slack as an alert channel, alongside Discord and Telegram
- Added support for custom DNS servers, with optional IPv6 addresses
- Added a button to clear the Windows DNS cache, which is now also cleared after every DNS change
- Redesigned the DNS page with a simpler layout and fewer options to choose between
- Improved the Connection page, which now highlights Cloudflare when it is your VPN or DNS provider

## v0.4.2

- Needs about 200 MB less memory while only the icon next to the clock is left

## v0.4.1

- DNS has its own page and can be encrypted now, over HTTPS or TLS, with Cloudflare, Google or Quad9
- Send all your traffic through Cloudflare's free WARP network, or only some programs over a local proxy. Nothing else to install
- Net Fusion sends much less over a slow second line
- It says when it needs a speed test to share your traffic well

## v0.4.0

- Net Fusion uses your WiFi, cable and phone at once for faster downloads, with a speed test for before and after
- Keeps running next to the clock when you close the window, with a switch in Settings
- Change your DNS in Settings, compare how fast each one answers, and go back to what you had
- Servers for PUBG, The Finals, Rainbow Six Siege and Marvel Rivals
- Adding a game server shows your ping to each city, the fastest first
- Connection says if a VPN is on and which DNS you use, and finds your router with Cloudflare WARP on
- Drag the cards on Connection by their top edge, and Reset layout puts them back
- A setup for Windows, with an uninstall
- The cat draws you a picture now, and a switch in Settings hides it

## v0.3.0

- New Connection page on Windows: shows if the lag is your WiFi, your provider or the game server
- Add the servers you play on, for Valorant, CS2 and more, and test how a game would play right now
- Notices when you start a game, and says what your ping spikes looked like
- A ping chart that goes back 30 days, the best time to play, and a log of internet outages
- Finds out if your traffic takes a detour, with a text you can send to your provider
- A checkup in Settings that shows if downloads make your games lag
- Game servers can be on the Status page too
- Put the cards of the Connection page where you want them
- A sidebar with pins, themes, your own color, and a switch for animations

## v0.2.1

- The settings gear is on every page now, right of the theme switch
- The update popup shows what's new before you install

## v0.2.0

- CrayonKat has its own window on Windows, and closing it stops everything
- New versions install with one click
- The old version comes back by itself if a new one doesn't start

## v0.1.2

- Warns you 14, 7, 3 and 1 days before a certificate runs out
- Tells your own dead internet connection from a dead site
- A site can be expected to answer with a certain text or status code
- A settings menu behind the gear, with Check now for updates
- Runs in Docker
- Fixes known security holes in Go

## v0.1.1

- The dashboard shows which version you have

## v0.1.0

- The first release
