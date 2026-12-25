# Security

## What we protect against

| Risk | Protection | Where |
|---|---|---|
| Harmful HTML in articles | Sanitised with an allowlist before it is stored. A Content Security Policy blocks scripts even if something slips through | `internal/feed/sanitise.go`, `internal/api/web.go` |
| Feeds that point at your private network | The address is checked at the moment of connecting, so redirects and DNS tricks are covered. Allow networks you need with `DAILYRILL_ALLOW_PRIVATE_NETWORKS` | `internal/feed/guard.go` |
| Harmful icons | Only real pictures up to 200 KB are kept, judged by content and not by name. They are shown as images and sent with a policy that blocks scripts | `internal/feed/icon.go`, `internal/api/reader.go` |
| Huge or endless responses | 10 MB limit after decompression, 20 seconds, 5 redirects. Very long articles are sanitised piece by piece, which needs little memory | `internal/feed/fetch.go` |
| Harmful files to import | Treated like a feed: sanitised, only web links, limits on size and on how much a file unpacks to. A damaged file is refused before anything changes. FreshRSS databases are opened read-only, and only plain columns of plain tables are read | `internal/userdata`, `internal/store/userdata.go`, `internal/store/freshrss.go` |
| Password guessing | At least 12 characters. Common words, keyboard rows, years, repeated characters and the username hardly count, so `Password2026!` is refused. Argon2id hashes. After 5 failures, a growing wait per address and username, counted over all servers | `internal/auth` |
| One user reading another's data | Every query filters by user, and every route is tested for it | `internal/store`, `internal/api` |
| Requests from other websites | Checked by the browser's `Sec-Fetch-Site` and `Origin` headers, plus `SameSite` cookies | `internal/api/server.go` |
| Stolen database | Session tokens are stored as hashes. Articles are not encrypted | `internal/auth/token.go` |

## Known limits

- **First start:** whoever opens a new server first creates the admin account. Set `DAILYRILL_ADMIN_USERNAME` and `DAILYRILL_ADMIN_PASSWORD`, or finish setup before exposing it.
- **Images load from the original sites,** so those sites see the reader's IP address. No referrer is sent. Feed icons are different: the server fetches and serves those itself.
- **Counters are shared:** `max_id` and the sync cursor count activity on the whole server. A user can tell that others are active, but not what they read.
- **Behind a proxy,** set `DAILYRILL_TRUSTED_PROXIES`. Otherwise all visitors appear to come from the proxy's address when login attempts are counted.
- **HTTPS** must come from a reverse proxy. DailyRill serves plain HTTP.

## Reporting a problem

Please report it in private. [SECURITY.md](../SECURITY.md) says how.
