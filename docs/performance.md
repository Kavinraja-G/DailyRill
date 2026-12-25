# Performance

Measured with `make bench` on 24 December 2026: Apple Silicon Mac with 10 CPU cores, 500 feeds, 1,000,000 articles, 200,038 of them unread. What each line means is in [bench/README.md](../bench/README.md).

| Speed | Typical | Slow (p95) | Target |
|---|---|---|---|
| Article list | 0.2 ms | 0.5 ms | 50 ms |
| Unread list | 0.2 ms | 0.4 ms | 50 ms |
| Folder of 100 feeds | 3.2 ms | 3.5 ms | 50 ms |
| Search, common word | 15 ms | 16 ms | |
| All feeds with unread counts | 8 ms | 11 ms | |
| Mark one feed read | 55 ms | 65 ms | |
| Mark 200,000 articles read | 6.3 s | 6.5 s | |

### Postgres

The same measurement on 25 December 2026, with Postgres 18 in a container on the same Mac.

| Speed | Typical | Slow (p95) |
|---|---|---|
| Article list, unread list | 1.3 ms | 2.7 ms |
| Folder of 100 feeds | 2.8 ms | 3.8 ms |
| Search, common word | 1.3 ms | 2.3 ms |
| Search, rare word | 53 ms | 59 ms |
| All feeds with unread counts | 10 ms | 11 ms |
| Mark one feed read | 12 ms | 108 ms |
| Mark 200,000 articles read | 3.1 s | 4.2 s |
| First fetch of 500 feeds (15,000 articles) | 14 s | |

SQLite needs 6 seconds for that first fetch, because nothing travels over a network. DailyRill itself uses about as much memory with either database; what Postgres needs comes on top. A million articles took 6.7 GB in Postgres.

### Memory with SQLite

| Memory | macOS | Linux container | Target |
|---|---|---|---|
| After a restart | 8 MB | 20 MB | 30 MB |
| Peak while fetching 500 feeds | 52 MB | 64 MB | 80 MB |
| Idle after that fetch | 45 MB | 36 MB | 30 MB, **missed** |

The Linux column comes from smaller runs with 16,000 to 20,000 articles. The two systems count memory differently, so compare each only with itself.

The first page load is 128 KB compressed: 81 KB of code and a 47 KB font. The target was 100 KB, **missed** mostly because of the font. Later visits load it from the browser's cache.

## Tried without success

For idle memory on Linux, neither calling `debug.FreeOSMemory` nor closing idle database connections made a real difference. About 12 MB of the total is the program file, which the system can take back when it needs memory.

## Worth knowing

- Marking many articles read works in batches of 5,000, so other changes get through in between.
- Eight feeds of 9 MB each arriving at once raised memory use to 225 MB (macOS, resident memory). On a very small server that follows many huge feeds, set `DAILYRILL_WORKERS` to 2 or 3.
- There is no comparison with other readers yet.
