# Data model

The schema is in [`internal/store/migrations`](../internal/store/migrations). All times are Unix seconds in UTC.

```mermaid
erDiagram
  users ||--o{ sessions : has
  users ||--o{ identities : "logs in with"
  users ||--o{ folders : owns
  folders |o--o{ folders : contains
  users ||--o{ feeds : follows
  folders |o--o{ feeds : holds
  feeds ||--o{ articles : publishes
  feeds ||--o| feed_icons : "is shown with"
  articles ||--|| article_contents : "has text"
  articles ||--|| article_search : "is indexed in"
```

## Things worth knowing

**Every user's data is separate.** Two people who follow the same site each have their own feed and article rows. This costs some duplicate storage and fetching. In return, queries, deletion and privacy stay simple.

**Article text is in its own table.** Marking an article read rewrites its row in `articles`. If the text were in that row, "mark all read" would rewrite all of it.

**The search index stores no text.** `article_search` is a contentless FTS5 table whose `rowid` is the article's id. A trigger removes entries when articles are deleted.

**Icons are stored here, not linked.** `feeds.icon` is a short hash of the picture and part of its address, so browsers can keep an icon for good and still notice a new one. `feed_icons` holds the picture itself.

**Search results are ordered by arrival.** The index can produce that order while reading. Sorting by date would mean loading every match of a common word first.

**`change_seq` drives syncing.** Each write that touches articles takes the next number from `meta` and stamps the changed rows. `GET /changes` returns everything after a given number, and `deleted_feeds` remembers what is gone. A client that applies all pages ends up with exactly the server's state.

**Articles are never deleted automatically.** They go when their feed is unfollowed. A retention setting does not exist yet.

## Indexes

| Index | Used for |
|---|---|
| `articles_newest`, `articles_unread`, `articles_starred` | The main lists, already in order |
| `articles_feed`, `articles_feed_unread` | One feed, folders, and unread counts |
| `articles_changes` | Syncing |

A folder list takes one page from each of its feeds and merges them. Its cost depends on the number of feeds, not on the number of articles in them.

## Changing the schema

Add `NNNN_name.sql` with the next number. Never edit a migration that has been released. On start-up, DailyRill backs up the database, then applies each new file in its own transaction. `PRAGMA user_version` holds the current number. An older program refuses to open a newer database.
