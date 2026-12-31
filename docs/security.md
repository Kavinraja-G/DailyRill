# Security

## What we protect against

| Risk | Protection | Where |
|---|---|---|
| Harmful HTML in articles | Sanitised with an allowlist before it is stored. A Content Security Policy blocks scripts even if something slips through | `internal/feed/sanitise.go`, `internal/api/web.go` |
| Feeds that point at your private network | The address is checked at the moment of connecting, so redirects and DNS tricks are covered. Allow networks you need with `DAILYRILL_ALLOW_PRIVATE_NETWORKS` | `internal/feed/guard.go` |
| Harmful icons | Only real pictures up to 200 KB are kept, judged by content and not by name. They are shown as images and sent with a policy that blocks scripts | `internal/feed/icon.go`, `internal/api/reader.go` |
| Huge or endless responses | Reading stops after 10 MB, counted after decompression, 20 seconds, 5 redirects. Very long articles are sanitised piece by piece, which needs little memory. At most 4 people at a time wait for a new feed; others queue | `internal/feed/fetch.go` |
| Harmful files to import | Treated like a feed: sanitised, only web links, limits on size and on how much a file unpacks to. A damaged file is refused before anything changes. FreshRSS databases are opened read-only, and only plain columns of plain tables are read | `internal/userdata`, `internal/store/userdata.go`, `internal/store/freshrss.go` |
| Password guessing | At least 12 characters. Common words, keyboard rows, years, repeated characters and the username hardly count, so `Password2026!` is refused. Argon2id hashes. After 5 failures, a growing wait per address and username, counted over all servers. An IPv6 address counts as its /64 network, because one customer has all of that | `internal/auth` |
| Stolen or guessed passwords | People can add an authenticator app or passkeys. Each code works once. After 5 wrong codes the wait doubles, up to 24 hours, counted for the account over all servers and addresses. Recovery codes have 80 random bits and still work during that wait, so an attacker cannot lock the owner out | `internal/api/security.go`, `internal/auth/codes.go` |
| Fake login pages | Passkeys only answer to the address in `DAILYRILL_BASE_URL`, and the device checks the person by fingerprint, face or PIN. Codes from an app do not protect against this | `internal/auth/passkeys.go` |
| Stolen sessions | Whoever changes how accounts are protected must have logged in within the last 10 minutes. This covers passwords, apps, passkeys, recovery codes, connecting a provider, and changing other people's accounts. People see where they are logged in, and can end each login. Everything that opens an account can be seen and removed: passkeys, the app, and the one connected login provider | `internal/api/server.go` |
| One user reading another's data | Every query filters by user, and every route is tested for it | `internal/store`, `internal/api` |
| Requests from other websites | Checked by the browser's `Sec-Fetch-Site` and `Origin` headers, plus `SameSite` cookies | `internal/api/server.go` |
| Stolen database | Session tokens and recovery codes are stored as checksums, and passwords as Argon2id hashes. Secrets of authenticator apps are encrypted with a key outside the database. Of passkeys, the server only has the public half. Articles are not encrypted | `internal/auth/token.go`, `internal/auth/secretkey.go` |

## Known limits

- **First start:** whoever opens a new server first creates the admin account. Set `DAILYRILL_ADMIN_USERNAME` and `DAILYRILL_ADMIN_PASSWORD`, or finish setup before exposing it.
- **Two-factor login is each person's choice.** There is no setting that forces it. Admins see under Settings > People who uses it.
- **Logins through OIDC skip the second step.** The provider has to ask for it. When someone confirms who they are, DailyRill tells the provider to ask again, but some providers do not.
- **Whoever controls the server controls the accounts.** The key for the secrets of authenticator apps helps against a stolen database or backup, not against someone who can read the server's files or memory.
- **Images load from the original sites,** so those sites see the reader's IP address. No referrer is sent. Feed icons are different: the server fetches and serves those itself.
- **Counters are shared:** `max_id` and the sync cursor count activity on the whole server. A user can tell that others are active, but not what they read.
- **Behind a proxy,** set `DAILYRILL_TRUSTED_PROXIES`. Otherwise all visitors appear to come from the proxy's address when login attempts are counted.
- **HTTPS** must come from a reverse proxy. DailyRill serves plain HTTP.

## Reporting a problem

Please report it in private. [SECURITY.md](../SECURITY.md) says how.
