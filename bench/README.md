# Benchmark

Measures a built binary on Linux or macOS. It starts the binary as a child with
a temporary data folder and serves the feeds itself; nothing leaves the machine.

```sh
make bench                                  # full run: 1,000,000 articles
make bench BENCH_FLAGS="-articles 20000"    # quick run (at least 16000)
go run ./bench -postgres "postgres://user:password@host/empty"   # on Postgres
go run ./bench -h                           # all flags
```

A full run needs several GB of free disk space in the temporary folder. Use an
otherwise quiet machine.

## What is measured

**First run.** 500 feeds of 30 items each are imported as OPML (100 of them in
one folder). The time runs from the import until every feed has been fetched.
Each feed has its own host so that the server's limit of two fetches per host
does not dominate: separate `127.0.x.y` addresses on Linux, separate
`*.localhost` names on macOS. The output says which was used, and says so if
neither works.

**Memory.** Linux: `VmRSS` and `VmHWM` from `/proc`. macOS: `phys_footprint` and
`phys_footprint_peak` from `footprint`. The two are not comparable: resident set
size includes clean pages of the binary, the footprint does not. "Settled" is
read after waiting `-settle` (one minute) following the first fetch.

**Latency.** The server is stopped, articles are added with SQL until there are
`-articles` of them (about 2 KB of HTML each, spread over a year, a fifth
unread), and it is started again. Times are whole HTTP requests over loopback,
including JSON, one at a time, `-samples` of each (50) after one warm-up.
"Mark everything read" runs five times, restoring the unread state in between,
so its p95 is the slowest run.

With `-postgres`, the articles are loaded in bulk, and the tables are vacuumed and analysed before measuring. The database must be empty, and keeps the data afterwards. The memory is that of DailyRill alone.

The daily backup is suppressed with an empty placeholder file, so that it does
not run during the measurements.

The targets are: idle below 30 MiB, first fetch below 80 MiB at its peak, and
p95 of the article lists below 50 ms.
