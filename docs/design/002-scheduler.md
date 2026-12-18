# 002 — Scheduler and worker pool

Status: Done · Phase 2 · written before the code (results: README "Performance", ADR 0001)

## Problem

`probe check` checks one target once and exits. A monitor has to run all the time and check many targets again and again, each on its own interval. The scheduler and worker pool do that.

I only watch 2–3 sites myself, but the design gets load-tested with thousands. That finds the limits before real use does, and it gives a real measured number: p99 lateness (see [Measuring](#measuring)).

## Scope

**In:**

- A monitors file
- A scheduler that knows which check is due next
- A fixed pool of workers that run the checks
- Lateness measurement, plus a load test against local fake servers
- A clean shutdown on SIGTERM

**Out, for now:**

- Database (Phase 3)
- API and login
- Alerts
- Multiple regions and the majority vote
- The status page (comes with the v0 deploy)

## Monitors

The list of monitors comes from a `monitors.json` file. There's no database until Phase 3, and Go reads JSON with the standard library, so there's no extra dependency.

Each monitor has a `name`, a `target` (any target `probe check` accepts, like `https://…` or `tcp://…`) and an `interval`:

```json
[
  {"name": "blog", "target": "https://example.com", "interval": "1m"},
  {"name": "db port", "target": "tcp://example.com:5432", "interval": "30s"}
]
```

The default interval is 1 minute, and the minimum is 10s. Checking more often hammers the site and can get the probe rate-limited or blocked, which shows up as a false DOWN.

Every check gets the same 15s timeout as `probe check`, even on a 10s monitor. Cutting it at the interval would turn a slow 10–15s answer into DOWN instead of DEGRADED. A check that runs past its next slot is fine: that slot is skipped and counted.

## Scheduling

**Finding the next check.** The monitors sit in a min-heap sorted by next run time. The soonest one is always on top, so the scheduler looks at the top, sleeps until it's due and hands it to a worker. There's no scan over all monitors. Adding or removing one takes about log n steps, about 13 for 5,000 monitors. Go has `container/heap` for this.

**Next run = planned time + interval.** If a check was due at 10:00:00 but started at 10:00:02, the next run is still 10:00:30, not 10:00:32. Counting from the actual start would let small delays add up (drift). At 2s late per run and 2,880 runs a day, that's 96 minutes of drift a day.

**One check per monitor at a time.** If the last check of a monitor is still running when the next one is due, the new one is skipped. Running two at once hits the site twice, and the results can land out of order, so an old DOWN could overwrite a newer UP.

**No catching up.** If the program was busy and a monitor missed 3 runs, it runs once and then goes back to the normal schedule. Old runs only tell you about the past, and running them all at once makes a burst that delays everything else.

**Jitter on the first run.** Each monitor's first run gets a random delay between 0 and its interval. Without it, 5,000 monitors on a 30s interval would all fire in the same second, then sit idle for 29 seconds. First run only is enough: because the next run counts from the planned time, the monitors stay spread out.

## Workers

**A fixed pool, not one goroutine per check.** Goroutines are cheap, so it isn't about memory. Every running check holds an open socket, and Linux often allows only 1,024 open files per program by default. CPU and bandwidth are limited too. A fixed pool caps how many checks run at once, so overload shows up as lateness instead of a crash.

**Pool size from Little's Law:** busy workers = checks per second × average check time. 5,000 monitors every 30s is about 167 checks per second. At about 0.5s per check, that's about 84 busy workers. Checks spend most of their time waiting on the network, not using CPU, so the pool can be much bigger than the number of cores. The pool starts at 100, is configurable, and the load test picks the final number. That choice gets its own ADR.

**A channel between scheduler and workers.** The scheduler sends due monitors on a jobs channel, and each worker receives the next one. Channels are safe to use from many goroutines, so no locks are needed.

**When all workers are busy, the scheduler waits.** Nothing is dropped, and lateness goes up, which is the honest signal of overload (backpressure). Dropping checks would keep lateness low but silently skip checks, so a down site could be missed.

## Results

Each result is one log line on stdout through `log/slog`. Lateness also goes into memory for the p99 calculation, and into OpenTelemetry metrics so it can be watched over time.

All HTTP checks share one `http.Client`. A new client per check means a new connection pool every time, and the old idle connections stay open until they time out. With thousands of checks they pile up until they hit the open-file limit. One client is safe to share between goroutines.

Keep-alive is off (`DisableKeepAlives: true`), so every check does DNS, TCP and TLS like a real visitor would. Reusing connections would be cheaper, but it would skip those steps and could hide a DNS or certificate problem. Each response body is still read and closed.

## Measuring

**Lateness** = when the check actually started − when it was scheduled. The clock starts at the scheduled time, not when a worker picks the check up (see coordinated omission under [Risks](#risks)). The check's own duration doesn't count: that's the site being slow, not the scheduler. Lateness measures only the part the scheduler and pool control.

**p99** comes from sorting all lateness values and taking the one 99% of the way up. With 10,000 values, that's the 9,900th. It means 99% of checks were at most that late. An average would hide the slow tail: 99 checks at 1ms and 1 at 10s average out to about 100ms, and the 10s one is exactly the kind that misses an outage. OpenTelemetry histograms give an estimate of p99. The sorted list gives the exact number for the report.

**Load test:**

- **Targets:** local fake servers that answer after a random 50–500ms delay, with some slow answers and some timeouts mixed in so they look like the real web.
- **Sizes:** 100, 1k, 5k, 10k monitors, then keep doubling until p99 goes over the goal.
- **Goal:** p99 lateness under 1s. The system counts as broken long before it crashes.
- **Interval:** 30s, with about 10 minutes per run (about 20 rounds), so the warm-up doesn't skew the result.

**Recorded with every run,** so the number means something:

- The machine (CPU, cores, RAM, OS) and the Go version
- Monitors, interval, workers, the fake-server delay and the test length
- CPU %, memory and goroutines
- Checks that ran vs checks expected, so skipped checks can't hide

## Shutdown

When SIGTERM arrives:

1. The scheduler stops at once and hands out no new checks.
2. Checks still waiting are dropped. They never started, so nothing is lost, and they run on the next start.
3. Running checks get a grace period of about 5s to finish. It has to be shorter than Docker's 10s, after which Docker kills the process. After the grace period they're cancelled and come back as UNKNOWN / CANCELED, not a false DOWN.
4. The program waits for every worker to finish, flushes logs and metrics, and exits.

Checks run on their own context, separate from the signal one. Otherwise SIGTERM would cancel them right away and there'd be no grace period.

## Testing

Waiting for real intervals makes tests slow and flaky: timing slips on a busy CI machine running `-race`.

- **Pure functions** hold the time logic, like `fromResponse` in Phase 1. Given the planned time, now and the interval, when's the next run? Table tests cover drift (10:00:30, not 10:00:32) and missed runs without waiting.
- **`testing/synctest`** from the standard library tests the scheduler and pool. The test runs in a bubble with fake time, so a 30s interval finishes instantly and the same way every run. No clock interface needed.
- Everything runs with `-race`.

## Risks

Things that could make the p99 number misleading:

1. **The fake servers run on the same machine.** They share the CPU with the probe and have no real DNS, TLS or network delay, so it isn't the real web. Tuning the code to this setup could make the number look better than it is in real use.
2. **Hardware.** The number only holds for the machine it was measured on, so it's always reported together with the machine.
3. **Coordinated omission.** If the clock started when a worker picked the check up, the time spent waiting in the queue would vanish, and p99 would look good exactly when the system is overloaded. That's why lateness starts at the scheduled time.
4. **Runs that are too short.** Warm-up skews the result, so each run lasts about 10 minutes.
