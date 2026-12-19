# 004 — Dashboard

Status: Done (2026-12-18) · notes on what changed while building it are marked **Built:**

## Problem

Adding a site means editing `monitors.json` by hand and restarting. That's fine for developers, but it's exactly where "easier than Uptime Kuma" breaks: in Kuma you click "Add monitor". CrayonKat runs as one program on the user's own machine (a laptop, an old PC, a Raspberry Pi), so the browser page it already serves is the natural place to manage monitors too.

## Scope

**In:**

- A dashboard at `/admin`: add, edit and delete monitors in the browser
- Changes saved to `monitors.json`, and applied right away without a restart
- First run without a file: start empty and say where to add sites
- The startup log prints the addresses to open the page from, including from other devices

**Out, for now:**

- Login. The dashboard only works on localhost until login exists (see [Security](#security)).
- Pausing monitors
- A database (Phase 3 decides on SQLite)
- Alerts (next, see 003)

## Saving

`monitors.json` stays the source of truth, in the same format as today, so hand-editing still works.

Every change is written safely: the new list goes to a temporary file in the same folder, gets flushed to disk, and then replaces the old file in one rename. A crash or power cut mid-save leaves either the old file or the new one, never half of each. This matters on a Raspberry Pi, where pulling the plug is a normal way to turn it off.

**One owner for the list.** A small type holds the current list behind a mutex, and every change goes through it: **validate** (the fields, the unique name, the maximum) → **save** → **apply** (to the scheduler and the store), all under the lock. Two changes submitted at the same moment then can't both read the old list and lose one of them, and a change the scheduler would refuse is refused before anything is saved. If saving fails (disk full, no permission), the dashboard shows the error and nothing changes, so the running monitors always match the file.

**Built:** the owner's methods take no request context. The file is saved before the running program is told, so a browser giving up mid-save must not stop the second step; only the program stopping does.

## Live changes

The scheduler's loop is the only goroutine that touches its queue, and that stays true. Changes reach it through a channel, the same way results do:

- **Add:** the monitor gets its first check within a few seconds, so the user sees a result right after saving.
- **Delete:** it's removed from the queue. If its check is running at that moment, the result is thrown away when it comes back instead of being re-queued or shown.
- **Edit:** a delete plus an add. A check of the old version that's still running is thrown away the same way, so an old target's result never shows up under the new settings.

**Generations, not names.** A name alone can't tell an old check from a new one after an edit: when the old check comes back, the scheduler would see a live monitor with that name and queue it again, leaving two copies. So every add or edit gets a new generation number, stored with the monitor's queue entry. The scheduler keeps the current generation per name, and drops any result, or any entry popped off the queue, whose generation isn't current. That also makes delete simple: nothing has to be dug out of the heap, the stale entry is just skipped when it comes up.

**Where the scheduler hears about changes.** The loop reads the change channel in its main select, and also while it waits to hand a job to a busy pool, so a dashboard save never hangs behind a 15s check. The channel is buffered, and the sender gives up when the program is stopping, so a save during shutdown can't hang either.

**A limit on the number of monitors.** There's a fixed maximum of 10,000 (the size already load-tested), and adding past it is refused with a clear message.

**Built:** the results channel isn't sized to the maximum after all. While the loop waits to hand a job to a busy pool it also takes results, so it never stops reading them, and a channel with one slot per worker is enough (each worker holds at most one result). That's smaller, and it can't jam however many monitors come and go.

**Built:** the order of the file is the order on both pages. A new monitor goes first, and `POST /admin/monitors/{name}/move` puts one right after another. It names the neighbour instead of a position, because positions shift when another tab adds or removes a monitor. A new order keeps every generation, so nothing is checked again.

The status page's store and the scheduler both learn about each change, so the page shows a new monitor right away (as "waiting for first check") and drops a deleted one.

## Pages

| Page | What it does |
|---|---|
| `GET /` | The public status page, as today |
| `GET /admin` | The list of monitors, each with Edit and Delete |
| `GET /admin/new` | The add form |
| `POST /admin/monitors` | Create |
| `GET /admin/monitors/{name}/edit` | The edit form |
| `POST /admin/monitors/{name}` | Save an edit |
| `POST /admin/monitors/{name}/move` | Change the order |
| `POST /admin/monitors/{name}/delete` | Delete |
| `GET /pictures/{file}` | A monitor's picture, also without the dashboard |

**The form:** name, a type dropdown (Website, Port, DNS, Certificate), the address, and an interval dropdown (30s, 1m, 5m, 15m, 1h). When editing a monitor whose interval isn't in the list (say `45s` from a hand-edited file), that value is added as the selected option, so saving never changes it quietly. The type picks the scheme, so users never type `tcp://` themselves. Errors from the existing validation show next to the field, with what the user typed kept in the form.

**Works without JavaScript.** Plain HTML forms. Scripts only add dragging and shrink a picture before it's sent; without them there's a "Move to top" button, and pictures can be at most 512 × 512 pixels. After every successful POST the browser is redirected back to `/admin`, so refreshing never submits the same change twice.

**Look:** the same style as the status page, with a header link between Status and Dashboard.

## Pictures

Added 2026-12-19. Each monitor can have a small round picture, or else it shows its first letter.

- **Where:** PNG files in `crayonkat-pictures/`, next to `monitors.json`, which holds the file name. In the JSON itself they'd make it unreadable for people. In the history database they'd need their own rules for renames and deletes, which an entry in the file gets for free.
- **Names are random** and a file is never changed, so browsers can keep it forever. A replaced picture is a new file, and the old one is deleted once no monitor uses it.
- **The browser cuts the picture to 192 × 192** before sending it. That way any type it can show works (also WebP and SVG), and CrayonKat needs no image library.
- **The server still trusts nothing.** It reads the size from the header before unpacking (a small file can hold gigabytes of pixels), then writes the pixels as a new PNG. Hidden data like a photo's GPS position is gone, and an SVG, which can carry scripts, is never served.

## Security

There's no login yet, so the dashboard must only be usable by the person sitting at the machine.

- **Localhost only.** The dashboard is only served when CrayonKat listens on a loopback address (the default, `127.0.0.1`). With `-addr :8080` the status page works for every device on the network, but `/admin` is off, and the startup log says why.
- **Other websites can't use it.** Even on localhost, any website open in the user's browser could send a form to `http://127.0.0.1:8080/admin/...` (cross-site request forgery). Go's `http.CrossOriginProtection` (Go 1.25+) rejects POSTs that come from another site.
- **DNS rebinding.** A malicious domain can point at `127.0.0.1` and then count as "same site". Dashboard requests are only accepted when the `Host` header, with its port stripped, is `localhost`, `127.0.0.1` or `::1`.

Login, when it comes, lifts the localhost-only rule. Until then, a server install (a VPS, Docker, the v0 deploy) runs with `-addr :8080`, so it has no dashboard and its monitors are edited in the file. The dashboard is for the main use case: CrayonKat on the user's own machine.

## First run and startup

- **No `monitors.json`:** start with an empty list instead of failing. The log says "no monitors yet, add some at http://127.0.0.1:8080/admin" and prints the **full path** of the file it will save to, so a typo in `-monitors` is easy to spot. An empty list in an existing file is allowed too.
- **Addresses:** the startup log prints where to open the page. With `-addr :8080` it also lists the machine's network addresses (like `http://192.168.1.20:8080`), so opening it from a phone on the same WiFi needs no lookup.
- **From anywhere:** a README section explains Tailscale (a private network between the user's own devices) and Cloudflare Tunnel (a public link). Nothing to build.

## Testing

- **Saving:** a round trip through save and load, a failed save leaves the old file untouched, and an empty or missing file loads as an empty list.
- **Live changes (synctest):** an added monitor gets checked within seconds, a deleted one stops, an edited one runs with the new settings, a result from a deleted or edited monitor that was in flight is dropped (and never queued twice), and a change sent while every worker is busy is still applied quickly.
- **The list owner:** two changes at once both land in the file; adding past the maximum or a duplicate name is refused before saving; a failed save changes nothing.
- **Store:** add and remove rows, in file order.
- **Dashboard (httptest):** each form creates, edits and deletes; invalid input shows the error and keeps the input; a POST from another origin is rejected; a request with a foreign `Host` is rejected; `/admin` is off when not on loopback.

## Tasks

1. Load accepts an empty or missing file; safe `Save`.
2. Scheduler, part 1: generation numbers on queue entries, dropping stale results and entries.
3. Scheduler, part 2: the change channel (add, edit, delete), read in both selects, the monitor maximum.
4. The list owner (validate → save → apply under one lock), and the store adding and removing rows.
5. Dashboard pages and forms (in a new `internal/admin` if it outgrows `internal/status`).
6. Security: loopback-only, cross-origin protection, Host check.
7. Wiring in `main`, startup addresses, README (including the "from your phone" guide).

## Risks

- **Hand edits while running are overwritten** by the next dashboard save. Reloading the file while running is left out; the README says to use one or the other.
- **No login means no remote editing.** Viewing from other devices works; changing monitors needs the machine itself (or a remote desktop) until login exists.
- **The file is the database.** Fine for hundreds or a few thousand monitors. Phase 3 moves to SQLite when history and settings need more than a list.
