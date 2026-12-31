# Changelog

What changes for people who use or run DailyRill, newest version first. Version numbers follow [Semantic Versioning](https://semver.org). Before 1.0:

- `0.1.1` only fixes things
- `0.2.0` adds something, or needs you to do something. The notes then start with **Before you update**

## Unreleased

## 0.2.0 - 2026-12-31

Good on a phone. There is nothing to do before you update.

### New

- Swipe on a phone. In the list, right marks an article read or unread, left stars it, and pulling down checks for new articles. In an article, left and right go to the next and the previous one
- On phones, the buttons of an open article are at the bottom, within reach of a thumb. The next article also works beyond the first 60, and closing an article shows its place in the list
- "Mark all read" can be undone
- Single sign-on is now tested with Pocket ID, Authentik and Authelia. [Configuration](https://github.com/Kavinraja-G/DailyRill/blob/main/docs/configuration.md#single-sign-on-oidc) says what each of them needs
- [How to put DailyRill on your home screen](https://github.com/Kavinraja-G/DailyRill/blob/main/docs/phone.md)

### Fixed

- Feeds larger than 10 MB, such as podcasts with a long history, now load with their newest articles
- Feeds without ids whose articles share one link showed only one of them. In such a feed, articles you know may appear once more as new
- If `DAILYRILL_OIDC_ISSUER` is missing, the log now says why there is no login button
- On Kubernetes, the first start after an update may take up to 10 minutes, so that a large database is not interrupted while it is copied

### Changed

- The licence is now the GNU AGPL, version 3. Version 0.1.0 stays under the Apache License 2.0

## 0.1.0 - 2026-12-25

The first release.

**Before you update:** if you ran DailyRill before this release, start with an empty data folder or database. The database changed several times on the way here. From now on, it is upgraded by itself.

### Reading

- Follows RSS, Atom and JSON feeds, and finds the feed of a website for you
- List and grid views, folders inside folders, stars, full-text search and keyboard shortcuts
- Dark and light themes, your own accent color, and adjustable article text. These follow your account into every browser
- New articles are announced while you read
- Works on phones, and can be installed there as an app
- Can remove articles some months after you read them. Unread and starred ones always stay

### Bringing your data, and taking it with you

- Import from FreshRSS with articles, stars and read marks
- Import and export of feeds and folders as OPML
- Export of everything as one file in a documented format, which any DailyRill can import

### Logging in

- With a password, a passkey or single sign-on (OIDC)
- Two-factor login with an authenticator app or passkeys, for everyone who wants it. Recovery codes help if a phone is lost, and so can an admin
- See where you are logged in, and log out other devices
- Changes to how accounts are protected want a login from the last 10 minutes

### Running a server

- One program for Linux, macOS and Windows, or a container for x86 and ARM
- SQLite inside, or Postgres 15 and newer
- Several people on one server, each with their own feeds
- Checked backups on a schedule you choose, for SQLite
- Manifests for Kubernetes. With Postgres, several copies can run side by side, and updates cause no interruption
- An HTTP API for other apps, described with OpenAPI

### Known limits

- Feeds larger than 10 MB cannot be loaded. This affects some podcasts with a long history
