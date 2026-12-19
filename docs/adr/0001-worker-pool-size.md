# ADR 0001: Fixed worker pool, 100 workers by default

- **Status:** accepted
- **Date:** 2026-12-18

## Context
The scheduler hands each due check to a worker. A check is almost all waiting on the network, so a worker is busy for as long as the target takes to answer. That makes the pool size the ceiling on throughput, by Little's Law:

> checks running at once = checks started per second × seconds per check

5,000 monitors every 30s is about 167 checks a second. At 0.5s each, that's about 84 checks running at once on average.

The pool size also decides what overload looks like. Too few workers and checks start late, then whole runs get skipped. Too many and a burst of slow targets opens thousands of connections at once.

## Options considered
1. **A goroutine per check, no limit:** never falls behind on paper. But nothing caps connections, memory or file descriptors, so a bad minute (thousands of targets timing out at 15s) piles up instead of showing as lateness. Overload has no clear signal.
2. **A fixed pool with a `-workers` flag (chosen):** a hard cap on concurrent checks. When it's too small, the scheduler blocks handing out work, which shows up as lateness and `skipped_late` in the per-minute log, a clear signal to raise it.
3. **Size the pool automatically** from the monitor count and measured latency: no setting to get wrong. But it's more code, and it needs latency history the program doesn't keep yet.

## Decision
A fixed pool, set with `-workers`, default **100**. That's Little's Law for 5,000 monitors at 30s with 0.5s checks (about 84), plus headroom.

Measured on 2026-12-16 (one laptop, test server answering in exactly 500ms; full table in [docs/development.md](../development.md#performance)):

| Monitors | Workers | Checks per minute (planned) | p99 lateness |
|---|---|---|---|
| 5,000 | 100 | 10,000 (10,000) | 45ms |
| 10,000 | 100 | ~11,900 (20,000) | 48s, ~8,000 runs skipped a minute |
| 10,000 | 200 | 20,000 (20,000) | 1.07ms |

100 workers topped out at ~11,900 checks a minute, matching the 12,000 that 100 / 0.5s predicts. Doubling the pool fixed the 10,000-monitor case.

## Consequences
- **Easy:** the limit is predictable. Capacity is roughly workers ÷ average check time, so users can size it with one division.
- **Easy:** overload is visible (`skipped_late` above 0) instead of silent, and the program degrades by checking less often rather than crashing.
- **Harder:** the default only fits up to about 5,000 monitors with fast targets. Slower real-world targets (1–2s) need proportionally more workers.
- **Revisit when:** `skipped_late` is regularly above 0 on real deployments, real check times turn out far from 0.5s, or stored latency history (Phase 3) makes automatic sizing cheap.
