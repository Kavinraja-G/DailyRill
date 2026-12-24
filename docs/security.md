# Security

## What we protect against

| Risk | Protection | Where |
|---|---|---|
| Harmful HTML in articles | Sanitised with an allowlist before it is stored. A Content Security Policy blocks scripts even if something slips through | `internal/feed/sanitise.go`, `internal/api/web.go` |
| Feeds that point at your private network | The address is checked at the moment of connecting, so redirects and DNS tricks are covered. Allow networks you need with `DAILYRILL_ALLOW_PRIVATE_NETWORKS` | `internal/feed/guard.go` |
| Huge or endless responses | 10 MB limit after decompression, 20 seconds, 5 redirects | `internal/feed/fetch.go` |
| Password guessing | Argon2id hashes. After 5 failures, a growing wait per address and username | `internal/auth` |
| One user reading another's data | Every query filters by user, and every route is tested for it | `internal/store`, `internal/api` |
| Requests from other websites | Checked by the browser's `Sec-Fetch-Site` and `Origin` headers, plus `SameSite` cookies | `internal/api/server.go` |
| Stolen database | Session tokens are stored as hashes. Articles are not encrypted | `internal/auth/token.go` |

## Known limits

- **First start:** whoever opens a new server first creates the admin account. Set `DAILYRILL_ADMIN_USERNAME` and `DAILYRILL_ADMIN_PASSWORD`, or finish setup before exposing it.
- **Images load from the original sites,** so those sites see the reader's IP address. No referrer is sent.
- **Counters are shared:** `max_id` and the sync cursor count activity on the whole server. A user can tell that others are active, but not what they read.
- **Behind a proxy,** set `DAILYRILL_TRUSTED_PROXIES`. Otherwise all visitors appear to come from the proxy's address when login attempts are counted.
- **HTTPS** must come from a reverse proxy. DailyRill serves plain HTTP.

## Reporting a problem

Please report vulnerabilities privately through the repository's Security tab on GitHub, not in a public issue.
