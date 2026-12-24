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
