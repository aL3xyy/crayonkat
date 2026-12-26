# Development

Building, testing and load-testing CrayonKat. Needs Go 1.26+.

## Performance

The number that matters for a scheduler is **lateness**: how long after its planned time a check actually starts. A check that starts late means an alert that arrives late. It's measured from the planned time, so time spent waiting for a free worker counts too.

Load test on 2026-12-16, every monitor an HTTP check at a 30s interval, 10 minutes per run:

| Monitors | Workers | Checks per minute (planned) | Skipped per minute | p50 | p99 | Max |
|---|---|---|---|---|---|---|
| 100 | 100 | 200 (200) | — | 0.6ms | 1.1ms | ~1.5ms |
| 1,000 | 100 | 2,000 (2,000) | — | 0.6ms | 1.1ms | ~2ms |
| 5,000 | 100 | 10,000 (10,000) | — | 0.56ms | 45ms | 94ms |
| 10,000 | 100 | ~11,900 (20,000) | ~8,000 (6,700–9,800) | 30–37s | 48s | 49s |
| 10,000 | 200 | 20,000 (20,000) | — | 0.49ms | 1.07ms | 32ms |

— means the run happened before skip counting existed; checks per minute matched the plan, so nothing was being skipped. The 10,000 / 100 skip count is from a rerun on 2026-12-17. It's the total only: that run's split into late and overrun came from a version that miscounted some late starts as overruns (fixed since).

Every one of the ~442,000 checks came back `UP`.

What the numbers show:

- **The worker pool sets the ceiling.** Each check took 500ms, so 100 workers can finish at most 100 / 0.5s = 200 checks a second, or 12,000 a minute (Little's Law). At 10,000 monitors, which need 20,000 a minute, it topped out at ~11,900.
- **Overload degrades gracefully.** When it fell behind, lateness leveled off at ~48s instead of growing forever, because a monitor that misses its slot skips to the next one instead of piling up a backlog. Monitors were checked about every 50s instead of every 30s, and nothing crashed. The skipped runs are the real cost: about 8,000 a minute, which matches 20,000 planned minus ~11,900 run. The lateness numbers only cover checks that ran, which is why the summary line also reports skipped runs, split in two: `skipped_late` means the pool started a check a whole interval late, so it needs more workers; `skipped_overrun` means a check itself ran past its next slot, which is a slow or dead target, not a scheduler problem.
- **Doubling the pool fixed it.** With 200 workers, 10,000 monitors ran on schedule with a p99 of ~1ms.

The test setup and its limits:

- One laptop (Ryzen 5 5600H, Ubuntu), with the scheduler and the test server on the same machine over loopback, so they shared the CPU and there was no real network in between.
- The test server answered every request with `200` after exactly 500ms. Real sites vary, and slower ones need more workers for the same load.

To run it yourself, start the test server in one terminal and the scheduler in another:

```bash
go build -o bin/ ./cmd/...
bin/fakeserver                          # answers every request after 500ms
bin/genmonitors -n 5000 -o load5000.json
bin/crayonkat -monitors load5000.json -addr 127.0.0.1:8081 > run.log
grep 'msg=lateness' run.log             # one summary per minute
```

## Tests

```bash
go test -race ./...
```

The tests don't need internet. They start real servers on `127.0.0.1` and cause each failure on purpose: a closed port for `REFUSED`, a reserved `.invalid` name for `DNS`, an untrusted self-signed cert for `TLS`, a connection closed with RST for `RESET`, and so on. They're table-driven and run with the race detector.

The script inside the pages has browser tests of its own: they open the real app in Chromium and click, drag and reload like a person would. How to set them up and run them: [e2e/README.md](../e2e/README.md).

## Licenses of others

`THIRD_PARTY_NOTICES.txt` has the licenses of everything from others in CrayonKat. It's built into the program, and Settings > Updates links to it. The page is `/licenses` and only opens on the computer CrayonKat runs on, because the text names versions. The Docker image has the file at `/THIRD_PARTY_NOTICES.txt`. After adding or updating a dependency, run `go generate .`, and a test fails if you forget. Something copied into the repository also needs a line in `cmd/makenotices`.

## Making a release

Only on the laptop with the release key (`~/.crayonkat-keys/release`, or set `CRAYONKAT_KEY`). Needs [GoReleaser](https://goreleaser.com/), the [GitHub CLI](https://cli.github.com/), logged in, and [Inno Setup](https://jrsoftware.org/isinfo.php) 6.3 or newer for the Windows setup. On Windows, run it from Git Bash.

```bash
scripts/release.sh v0.1.1
```

First write what's new into `CHANGELOG.md`, under `## v0.1.1`. Those points go into the signed list, and the update popup shows them.

It refuses to start unless `main` is clean, pushed and green in CI. Then it tags the commit, lets GoReleaser build every system into a draft release, checks that the built program says exactly that version, builds `CrayonKat-Setup.exe` around the Windows program with Inno Setup, writes `release.json` with `cmd/makelist`, signs it (`ssh-keygen` asks for the key's password) and uploads it. It publishes only after you say yes. Running it again after a failure is fine.

To try the build without tagging or uploading anything: `goreleaser release --snapshot --clean`. The files end up in `dist/`. To try only the setup: `pwsh scripts/setup-test.ps1` builds it and installs, reinstalls and uninstalls it without a window. Not on a machine where CrayonKat is installed for real: it refuses there.

Why it works this way, and what to do if a key is ever stolen: [design note 007](design/007-releases-and-updates.md).

## Design notes

- [Requirements](design/000-requirements.md): what CrayonKat must do and why
- [Probe design](design/001-probe.md): how `probe check` works, the decisions behind it, and its known limits
- [Scheduler design](design/002-scheduler.md): how checks are timed and spread across workers, and how lateness is measured
- [Status page and alerts design](design/003-status-and-alerts.md): the results store, the status page, and how alerts work
- [Dashboard design](design/004-dashboard.md): adding and editing monitors in the browser, live changes to the scheduler, and the localhost-only security rules
- [UI design](design/005-ui.md): the status page, its details, the theme switch and the cat
- [History design](design/006-history.md): keeping results across restarts, uptime over days and outages
- [Downloads and updates](design/007-releases-and-updates.md): the version, the data folder, signed releases and the update notice
- [Your own connection](design/008-connection.md): router, internet and game server
- [Windows installer](design/010-windows-installer.md): the setup wizard, where it installs, and how it works with the one-click update
- [ADR 0001: worker pool size](adr/0001-worker-pool-size.md): why the pool is fixed at 100 workers by default, with the measured limits
- [ADR 0002: SQLite for history](adr/0002-sqlite-for-history.md): why SQLite and this driver, with what it costs in memory
