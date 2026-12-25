# Data model

The schema is in [`internal/store/migrations`](../internal/store/migrations), once for SQLite and once for Postgres. The tables and columns are the same. All times are Unix seconds in UTC, and truth values are 0 or 1.

```mermaid
erDiagram
  users ||--o{ sessions : has
  users ||--o{ identities : "logs in with"
  users ||--o| app_codes : "confirms with"
  users ||--o{ passkeys : "logs in with"
  users ||--o{ recovery_codes : "keeps for emergencies"
  users ||--o{ folders : owns
  folders |o--o{ folders : contains
  users ||--o{ feeds : follows
  folders |o--o{ feeds : holds
  feeds ||--o{ articles : publishes
  feeds ||--o| feed_icons : "is shown with"
  articles ||--|| article_contents : "has text"
  articles ||--|| article_search : "is indexed in"
```

`login_attempts` and `pending` hold short-lived data for logging in, and are cleaned up as they are used. `pending` is for whatever one request starts and a later one finishes: a login at an OIDC provider, the second step of a login, or adding a passkey.

## Things worth knowing

**Every user's data is separate.** Two people who follow the same site each have their own feed and article rows. This costs some duplicate storage and fetching. In return, queries, deletion and privacy stay simple.

**There is no column for "two-factor login is on".** It is on when the user has a row in `app_codes` or `passkeys`, so the two can never disagree.

**A login makes a new session** and ends the one that the browser had. `sessions.created_at` therefore also says when the person last proved who they are.

**Article text is in its own table.** Marking an article read rewrites its row in `articles`. If the text were in that row, "mark all read" would rewrite all of it.

**The search index stores no text.** In SQLite, `article_search` is a contentless FTS5 table whose `rowid` is the article's id, and a trigger removes entries when articles are deleted. In Postgres it is a table with a `tsvector`.

**DailyRill splits text into words itself,** in `internal/store/search.go`. It ignores case and accents. Both databases therefore find the same articles, and Postgres needs no extension.

**Icons are stored here, not linked.** `feeds.icon` is a short hash of the picture and part of its address, so browsers can keep an icon for good and still notice a new one. `feed_icons` holds the picture itself.

**Search results are ordered by arrival.** SQLite's index can produce that order while reading; sorting by date would mean loading every match of a common word first. Postgres looks through the newest 5,000 articles, and turns to the word index if that does not fill the page.

**`change_seq` drives syncing.** Each write that touches articles takes the next number from `meta` and stamps the changed rows. `GET /changes` returns everything after a given number, and `deleted_feeds` remembers what is gone. A client that applies all pages ends up with exactly the server's state.

**Articles stay unless the user wants otherwise.** They go when their feed is unfollowed. Under Settings, people can also have read articles removed some months after reading. `articles.read_at` holds that time. Unread and starred articles are never removed. The work is in `internal/store/cleanup.go`, and runs every hour.

**`removed_articles` remembers what was removed.** Feeds often keep listing an article for a long time, and without this it would come back as new. An entry goes once the feed has not listed the article for 90 days. The table also tells syncing clients what is gone. A client that was away for more than 60 days has to start over, because entries may be missing by then.

**Imports write in batches.** They come from a DailyRill export (`internal/userdata`) or a FreshRSS database (`internal/store/freshrss.go`), and to support another kind of file, implement `ImportSource`. `internal/store/userdata.go` hands the database up to 500 articles as one JSON value instead of sending statements one by one, which matters when Postgres is on another machine. Each batch is one short write, so other people hardly notice. An article that the cleanup had removed gets its old id back, because syncing clients may still know it by that.

**`users.settings` is a JSON object** with only what the user changed. `internal/store/settings.go` holds the defaults and checks every change.

## Indexes

| Index | Used for |
|---|---|
| `articles_newest`, `articles_unread`, `articles_starred` | The main lists, already in order |
| `articles_feed`, `articles_feed_unread` | One feed, folders, and unread counts |
| `articles_changes` | Syncing |
| `articles_done` | Removing old read articles |

A folder list takes one page from each of its feeds and merges them. Its cost depends on the number of feeds, not on the number of articles in them.

## Changing the schema

Add `NNNN_name.sql` with the next number to both folders. Never edit a migration that has been released. During an update, servers of the version before still work with the new schema, so add things first and remove old ones a release later. On start-up, DailyRill backs up a SQLite database, then applies each new file in its own transaction. `PRAGMA user_version`, or the table `schema_version` in Postgres, holds the current number. An older program refuses to open a newer database.
