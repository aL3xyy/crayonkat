# ADR 0002: SQLite for history, with the modernc.org/sqlite driver

- **Status:** accepted
- **Date:** 2026-12-19

## Context
History has to survive a restart ([design 006](../design/006-history.md)). CrayonKat is one program that people run on a laptop or a Raspberry Pi with nothing else to install, and prebuilt downloads for every platform come next. Only one goroutine writes, and the data is checks over time, hourly totals and outages.

## Options considered
1. **PostgreSQL:** many writers and many machines. But it's a second program to install, run and upgrade, for a load one file can handle.
2. **SQLite with `mattn/go-sqlite3`:** the original C code, and fast. But it needs a C compiler, and a separate cross-compiler for every platform a download is built for.
3. **SQLite with `modernc.org/sqlite` (chosen):** SQLite translated to Go. `go build` makes every platform from one machine. But it's slower than the C version and a large dependency.
4. **bbolt:** small and pure Go, but without SQL, so every total, range and upgrade is hand-written.
5. **Own files:** no dependency, but crash recovery, cleanup and queries would all have to be written and tested here.

## Decision
SQLite in one file, through `modernc.org/sqlite`.

Measured on 2026-12-19 (one laptop, Linux amd64, plain HTTP checks against a local test server every 30s, nobody opening the page, after 55 seconds). The SQLite version saved one check per monitor every 5 seconds, 6 times the real rate:

| | Without | With SQLite |
|---|---|---|
| Memory, 4 monitors | 12.9 MB | 17.1 MB |
| Memory, 1,000 monitors | 29.9 MB | 35.7 MB |
| Program size (stripped) | 9.4 MB | 13.7 MB |

Saving 1,000 checks and their hourly totals in one transaction took about 18ms.

With cgo off, it builds for Linux (amd64, arm64, armv7, armv6), Windows (amd64, arm64) and macOS (amd64, arm64) from that same laptop. Only the Linux amd64 build was run.

## Consequences
- **Easy:** still one program and nothing to install. A backup is one file.
- **Easy:** downloads for every platform come from one machine, without C compilers.
- **Harder:** about 4 to 6 MB more memory and a 4 MB bigger program.
- **Harder:** one machine only. Several servers sharing the data would need another database.
- **Revisit when:** saving can't keep up in the load test, or memory grows well past these numbers over days of running.
