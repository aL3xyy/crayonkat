# 006 — History that survives a restart

Status: Done · written before the code, then brought up to date with it

## Problem

CrayonKat remembers the last 60 checks per site, in memory. Two things follow from that:

- **A restart forgets everything.** Update the program or reboot the Pi, and every bar is empty again.
- **The questions people ask can't be answered.** "How was my site this month?" and "when was it last down, and for how long?" both need more than an hour of checks.

Alerts need it too. Without a record of which outages were already reported, a restart during an outage sends the same DOWN alert twice ([003](003-status-and-alerts.md), Risks).

## Scope

**In:**

- A database file that keeps checks, hourly totals and outages across restarts
- The status page's last 60 checks filled from it at startup
- On the details page: uptime over 24 hours, 7 days and 30 days, a 24-hour response chart, and a list of outages

**Out, for now:**

- Sending alerts ([003](003-status-and-alerts.md)). They come right after this and use the outages stored here.
- Moving the monitor list into the database
- Long-range uptime on the main status page (see Reading)
- Exporting data, and choosing how long history is kept

## Decisions

### SQLite, not PostgreSQL

SQLite is a library that runs inside CrayonKat and stores everything in one file. PostgreSQL is a separate server that someone has to install, run and upgrade.

| Option | For | Against |
|---|---|---|
| **SQLite** | Nothing to install, one file to back up, real SQL | One writer at a time, one machine |
| PostgreSQL | Many writers, many machines | A second program to set up, which breaks "one program, nothing else" |
| Own append-only files | No dependency | Queries, crash recovery and cleanup would all have to be written and tested here |
| bbolt (key-value file) | Pure Go, small | No SQL, so every total and range is hand-written |

One writer at a time is fine here: only one goroutine ever writes. There's no "either database" interface. Only one is used, so it would be structure for later.

### The `modernc.org/sqlite` driver

It's SQLite translated to Go, so it builds without a C compiler. That matters for the next step, prebuilt downloads for Linux, Windows, macOS and the Raspberry Pi, which plain `go build` can then make from one machine. The usual driver, `mattn/go-sqlite3`, is faster but needs a C cross-compiler for every platform.

**The cost:** it's a big dependency. It adds about 4 to 6 MB of memory and 4 MB to the program file ([ADR 0002](../adr/0002-sqlite-for-history.md) has the numbers). The README's memory numbers get measured again once everything here is built.

### `monitors.json` stays

The file works, it can be edited by hand, and with `-addr :8080` it's the only way to edit monitors, because the dashboard is off until there's a login. Moving the list into the database would take that away.

So the file says **what to check**, and the database says **what happened**.

## The file

`crayonkat.db`, in the same folder as the monitors file, or wherever `-db` points. The startup log prints the full path. It's created readable only by its owner, because targets can contain passwords or tokens. Windows has no such file modes, so there it follows the folder's permissions.

```sql
-- One row per site that was ever checked.
CREATE TABLE monitors (
    id     INTEGER PRIMARY KEY,
    name   TEXT NOT NULL,
    target TEXT NOT NULL,
    UNIQUE (name, target)
) STRICT;

-- Every check, kept for a short time.
CREATE TABLE checks (
    monitor_id  INTEGER NOT NULL REFERENCES monitors(id),
    at          INTEGER NOT NULL,  -- when it finished, Unix milliseconds
    status      TEXT NOT NULL,
    reason      TEXT NOT NULL,
    status_code INTEGER NOT NULL,
    latency_us  INTEGER NOT NULL,
    cert_expiry INTEGER,           -- Unix seconds, NULL unless the check spoke TLS
    PRIMARY KEY (monitor_id, at)
) STRICT, WITHOUT ROWID;

-- Totals per hour, kept for longer.
CREATE TABLE hours (
    monitor_id INTEGER NOT NULL REFERENCES monitors(id),
    hour       INTEGER NOT NULL,   -- start of the hour in UTC, Unix seconds
    up         INTEGER NOT NULL,   -- UP and DEGRADED
    down       INTEGER NOT NULL,
    PRIMARY KEY (monitor_id, hour)
) STRICT, WITHOUT ROWID;

-- One row per outage.
CREATE TABLE incidents (
    id         INTEGER PRIMARY KEY,
    monitor_id INTEGER NOT NULL REFERENCES monitors(id),
    started_at INTEGER NOT NULL,   -- the first failed check, Unix milliseconds
    ended_at   INTEGER,            -- NULL while it's still down
    ended_by   TEXT,               -- 'recovered' or 'removed', NULL while it's still down
    reason     TEXT NOT NULL
) STRICT;

CREATE INDEX incidents_by_monitor ON incidents (monitor_id, started_at);

-- The last warning that went out about a certificate. A renewed one has a new
-- expiry date, so its warnings start over.
CREATE TABLE cert_warnings (
    monitor_id INTEGER NOT NULL REFERENCES monitors(id),
    expiry     INTEGER NOT NULL,   -- Unix seconds
    days       INTEGER NOT NULL,   -- the limit it was about: 14, 7, 3 or 1
    PRIMARY KEY (monitor_id, expiry)
) STRICT, WITHOUT ROWID;
```

`WITHOUT ROWID` stores the rows in primary key order. All checks of one monitor sit next to each other, sorted by time, so "the last 24 hours of shop" is one short read instead of jumping around the file.

SQLite ignores `REFERENCES` unless it's told not to, so `foreign_keys` is switched on for every connection.

UNKNOWN counts as neither up nor down, the same rule the status page uses.

**Changing the tables later:** SQLite has a built-in number for this, `user_version`. Numbered SQL files are embedded in the program, and at startup the ones above the stored number run in one transaction, so a failed upgrade changes nothing. A database from a newer CrayonKat is refused with a clear message instead of being guessed at.

## How long things are kept

| What | Kept for | Why |
|---|---|---|
| Checks | 48 hours, or the last 60 checks if that's longer. Sites no longer in the list get the plain 48 hours | Feeds the 24-hour chart and the bars. A monitor on a 24h interval needs 60 days to fill 60 bars |
| Hourly totals | 90 days | The page needs 30. The rest is spare, because deleted history can't be rebuilt |
| Outages | Forever | A few rows a month |
| Certificate warnings | Forever | One row per certificate that got one |

Keeping every check for 30 days isn't needed for an uptime number, and it adds up fast:

| Monitors | Interval | Checks a day | Checks in 48h | Hourly rows in 90 days |
|---|---|---|---|---|
| 20 | 1m | 28,800 | 57,600 | 43,200 |
| 1,000 | 1m | 1.4 million | 2.9 million | 2.2 million |
| 10,000 | 30s | 28.8 million | 57.6 million | 21.6 million |

These are calculated, not measured. In the load test, 62,079 checks with their hourly totals took 2.8 MB, about 46 bytes a check. At that size, 48 hours is about 3 MB for 20 monitors and 2.6 GB for 10,000 every 30 seconds.

The cleanup runs on the writer, once an hour and right after a start, in small steps between the saves, so it never holds up new results for long. It's skipped after a failed save, because the list in the file may be out of date then.

Deleted rows leave space that SQLite fills again. So the file stops growing after a while, but it doesn't get smaller.

## Writing

The scheduler's callback must never wait ([003](003-status-and-alerts.md)), and a disk can be slow. So results go through a queue:

```
scheduler → onResult → status store (memory)
                     → queue → writer goroutine → crayonkat.db
dashboard → list changes ↗
```

- **The writer owns all writes.** It collects results and saves them every 5 seconds in one transaction, checks and hourly totals together, so the two can't disagree. One transaction per check would mean far more disk work, and SD cards wear out from writes.
- **Only list changes create rows in `monitors`.** The writer keeps the current sites in memory, and a result for any other name is dropped. So a late result can't bring back a site that was just renamed or removed.
- **A waiting check points to its site's row, not to a name.** So it doesn't matter whether a rename is saved before or after it, and list changes don't have to go through the queue.
- **A full queue drops the result** for history and counts it in the log. The status page still shows it, because that comes from memory.
- **A failed save is logged and its checks are dropped.** List changes, renames and outage changes aren't: they stay in memory and are tried again with the next save, because losing one would leave the history wrong for good. With a full disk, checks, the page and alerts keep working. The log repeats at most once a minute, so a full disk isn't made worse by its own log.

**What a crash loses:** up to 5 seconds of checks. A rename in those seconds is lost too, and the site starts over. On a power cut, SQLite's WAL mode with `synchronous=NORMAL` may also lose the last few saves, but doesn't corrupt the file. Losing a few seconds of history is fine. Syncing the disk on every save to avoid it isn't worth it.

**Stopping:** `Run` returns once every last result went through `onResult`. Then the alerter (003) sends its last messages, for 2 seconds at most, and after it the writer saves what's left, for 2 seconds at most. The writer goes last so it can note what was sent. With the scheduler's 5 second grace period, that's 9 seconds, under Docker's 10.

## Outages

An outage starts after **2 failed checks in a row**, counted from the first of them, and ends on the first UP or DEGRADED. UNKNOWN changes nothing. These are exactly the alert rules in 003, so there is one piece of code for both: an outage on the page and an alert on the phone can never disagree. "Last outage" on the status page follows them too, so a single failed check turns a site red but isn't an outage.

That code is a pure function over the results, kept apart from the database. It doesn't wait for a save, so alerts still go out when the disk is full.

**After a restart** it picks up from the database: which outages are still open, and the last checks, so one failure before the restart and one after still count as two. Not if CrayonKat was off for longer than two intervals, because nobody knows what happened in between. An open outage isn't opened again.

**An open outage doesn't prove anyone was told.** The program can die between saving the outage and sending the message. So `incidents` also has the times the two alerts went out (`down_sent_at`, `recovered_sent_at`), set only after a message was sent. At startup, an open outage with no "DOWN sent" time gets its alert. If the program dies right after sending but before saving that, the alert goes out twice. Twice is better than never.

**A site that's removed or gets a new target** ends its open outage as `removed`, without a RECOVERED message. At startup the same happens to open outages of sites that aren't in the file. Otherwise adding the site back weeks later would continue one weeks-long outage and hide the new one.

## Reading

- **At startup:** the last 60 checks of each monitor go into the in-memory store. After that, the status page never touches the database. With 10,000 monitors this makes the start about 0.9s slower (1.2s instead of 0.3s on the laptop), and about the same with five times as many stored checks.
- **Details page:** the uptime numbers add up at most 721 hourly rows. The chart groups 24 hours of checks into a fixed number of points, so a 10 second monitor (8,640 checks) doesn't send a huge page. A point covers 10 minutes, or two intervals if that's longer. Monitors checked less than about every 2 hours get no chart, because only a few points would be left. A group with a failure in it is always shown as one, never averaged away.
- **Two details pages read at a time** (since 2026-12-20). The page can be public, and it's the only expensive thing a visitor can ask for. Others wait up to 3 seconds and then come without the history. Measured on the Windows laptop with one site checked every 10 seconds, 48 hours of checks and 200 visitors reloading for 10 seconds: memory peaked at 56 MB instead of 291 MB, with 592 pages a second instead of 1,550.
- **Main status page:** no 30-day numbers, because that would add up every hour of every monitor on each visit. It can come later if people ask.

**Being honest about gaps:**

- Uptime is "checks that passed", not "minutes up". While CrayonKat is off nothing is checked, so that time counts as neither.
- With 3 days of history, the 30-day number says since when ("since 16 Dec 10:42"), not a confident 100%.
- After a restart, the old checks fill the bars but don't count as the current state. A site whose last check is older than two intervals (plus the 15 seconds a check can take) shows "Waiting" until the next one.
- The windows start on a full hour, so "24 hours" can include up to an hour more.

## Renaming and removing

- **Renaming a site in the dashboard keeps its history.** Today it starts over, which is fine for an hour of checks but not for a month. The dashboard passes on the old and the new name, and the writer gets the rename before the scheduler gets the new list, so the first check under the new name always finds the right history. If a removed site still has history under the new name and the same target, the renamed site's history replaces it.
- **A new target starts over,** because it's a different site. That includes changing the name and the target in one save.
- **Renaming by editing the file starts over too.** There's no way to tell a rename from a removal plus a new site.
- **Removing a site doesn't delete its history right away.** It stops showing, and the cleanup removes it as it gets old. Once its checks and hourly totals are gone, after 90 days, its outages and then its `monitors` row go too. Adding the same name and target back brings it back, on the status page after the next restart. It's also a safety net: starting once with the wrong `-monitors` path must not wipe a month of data.

## When the database won't open

A damaged file, no permission or a newer version stops the program at startup with the file's path and the reason. It never deletes or replaces the file by itself.

## Testing

- **Real SQLite files in `t.TempDir()`,** no mocks. They're fast, and mocks would hide SQL mistakes.
- **Outage rules:** table tests for every case in 003, plus a restart between two failures.
- **Restart:** write, close, open again, and the last 60 checks come back in order.
- **Renames and removals:** a rename keeps history, a result under the old name that arrives late is dropped, a rename onto a removed site's name works, and a removed or re-targeted site's outage is closed.
- **Failed saves:** checks are dropped, and an outage change is saved once the disk works again.
- **Cleanup:** removes a deleted site completely after 90 days, keeps 48 hours, keeps 60 checks of a 24h monitor, removes what's older.
- **Hourly totals:** match a plain count of the checks, across an hour change.
- **Queue:** `onResult` returns right away while the writer is stuck, and drops are counted.
- **Upgrades:** an older database is upgraded with its data intact, and a newer one is refused.
- **Stopping:** the last results are in the file.

**Measured before it counts as done:** memory and program size before and after, file size per 100,000 checks, and the load test from [002](002-scheduler.md) again, to prove that saving doesn't make checks start late.

**Load test on 2026-12-19:** 10,000 monitors every 30s, 200 workers, 3 minutes per run, on the laptop and test server from [development.md](../development.md#performance). Both kept to 20,000 checks a minute with nothing skipped. Lateness is the range over the three one-minute summaries:

| | Without history | With history |
|---|---|---|
| p50 lateness | 0.50–0.51ms | 0.50–0.51ms |
| p99 lateness | 1.13–1.14ms | 1.09–1.10ms |
| Max lateness | 41–42ms | 27–28ms |
| Memory at the end | 152.5 MB | 166.2 MB |
| CPU time | 30.8s | 32.2s |

The small differences in lateness are noise between runs, not a speedup. On stop, all 62,079 checks in the log were in the file. The laptop has a fast SSD, so a slow SD card is still untested.

**With everything built, on the same laptop and day:**

- **Memory after 55 seconds, HTTP checks every 30s:** 17.6 MB with 4 sites, 37.2 MB with 1,000. The stripped program is 13.8 MB.
- **Cleanup under load:** 10,000 monitors every 30s, starting with 3 million checks that were 3 days old. In the first 66 seconds it deleted 261,000 of them, p99 lateness stayed at 1.07ms (max 16ms), nothing was skipped, and all 21,611 new checks were in the file. Memory was 200 MB at the end of that run.
- **Details page:** 2 to 4ms with a month of history at a 1-minute interval.

## Tasks

1. ✅ Open the file, create the tables, run upgrades. Measure memory and program size. [ADR 0002](../adr/0002-sqlite-for-history.md): SQLite and the driver.
2. ✅ The writer: queue, batches, hourly totals.
3. ✅ Wire it in and save on stop. Run the load test now, so a problem with the driver shows up before more is built on it.
4. ✅ Fill the status page at startup.
5. ✅ List changes: renames that keep history, removed sites.
6. ✅ Cleanup.
7. ✅ Outage rules as a pure function.
8. ✅ Store outages and pick them up after a restart.
9. ✅ Details page: uptime over 24h / 7d / 30d, and the outage list.
10. ✅ Details page: the 24-hour chart.
11. ✅ Update the README and usage guide with the measured numbers.

Alerts (003) start after task 8, and don't need to wait for the rest.

## Risks

- **The file is on one disk.** If the disk dies, the history is gone. The usage guide will say how to copy it safely: stop CrayonKat first, or the newest data may still be in the `-wal` file next to it.
- **Network drives.** SQLite's WAL mode doesn't work on them. The usage guide will say so.
- **Two CrayonKats on one file** would count every check twice. Not prevented, only documented.
- **Outages span the time CrayonKat was off.** If it stops during an outage and finds the site up three days later, the outage shows three days, because nobody saw when it really ended. The status page does the same: "Up for over 3 days" can include time nobody checked.
- **The clock jumping** (a Pi without a battery clock starts with a wrong time until it syncs) can put checks in the wrong hour. Accepted.
