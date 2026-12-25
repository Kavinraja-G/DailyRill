-- The same tables as for SQLite; see migrations/sqlite. Times are Unix seconds
-- and truth values are 0 or 1 here too, so that both run the same queries.

CREATE TABLE meta (key TEXT PRIMARY KEY, value BIGINT NOT NULL);
INSERT INTO meta VALUES ('change_seq', 0);

CREATE TABLE users (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  username      TEXT NOT NULL,
  password_hash TEXT NOT NULL DEFAULT '',
  is_admin      SMALLINT NOT NULL DEFAULT 0,
  disabled      SMALLINT NOT NULL DEFAULT 0,
  created_at    BIGINT NOT NULL,
  settings      TEXT NOT NULL DEFAULT '{}' -- JSON; only what the user changed
);
CREATE UNIQUE INDEX users_username ON users (lower(username));

CREATE TABLE identities (
  issuer  TEXT NOT NULL,
  subject TEXT NOT NULL,
  user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  PRIMARY KEY (issuer, subject)
);
CREATE INDEX identities_user ON identities (user_id);

CREATE TABLE sessions (
  token_hash BYTEA PRIMARY KEY,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at BIGINT NOT NULL,
  expires_at BIGINT NOT NULL
);
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

-- Failed logins, by a digest of address and name.
CREATE TABLE login_attempts (
  key           TEXT PRIMARY KEY,
  failures      INTEGER NOT NULL,
  last_at       BIGINT NOT NULL,
  blocked_until BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX login_attempts_last ON login_attempts (last_at);

-- OIDC logins on their way to the provider and back.
CREATE TABLE oidc_logins (
  state        TEXT PRIMARY KEY,
  nonce        TEXT NOT NULL,
  verifier     TEXT NOT NULL,
  link_user_id BIGINT NOT NULL,
  expires_at   BIGINT NOT NULL
);
CREATE INDEX oidc_logins_expiry ON oidc_logins (expires_at);

CREATE TABLE folders (
  id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id   BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  parent_id BIGINT REFERENCES folders(id),
  name      TEXT NOT NULL
);
CREATE INDEX folders_user ON folders (user_id);
CREATE INDEX folders_parent ON folders (parent_id);

CREATE TABLE feeds (
  id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id         BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  folder_id       BIGINT REFERENCES folders(id),
  url             TEXT NOT NULL,
  site_url        TEXT NOT NULL DEFAULT '',
  feed_title      TEXT NOT NULL DEFAULT '',
  custom_title    TEXT NOT NULL DEFAULT '',
  etag            TEXT NOT NULL DEFAULT '',
  last_modified   TEXT NOT NULL DEFAULT '',
  last_fetch_at   BIGINT,
  next_fetch_at   BIGINT NOT NULL DEFAULT 0,
  error_count     INTEGER NOT NULL DEFAULT 0,
  last_error      TEXT NOT NULL DEFAULT '',
  icon            TEXT NOT NULL DEFAULT '',
  icon_checked_at BIGINT NOT NULL DEFAULT 0,
  UNIQUE (user_id, url)
);
CREATE INDEX feeds_due ON feeds (next_fetch_at);
CREATE INDEX feeds_folder ON feeds (folder_id);

CREATE TABLE feed_icons (
  feed_id      BIGINT PRIMARY KEY REFERENCES feeds(id) ON DELETE CASCADE,
  content_type TEXT NOT NULL,
  data         BYTEA NOT NULL
);

CREATE TABLE articles (
  id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  feed_id      BIGINT NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
  published_at BIGINT NOT NULL,
  is_read      SMALLINT NOT NULL DEFAULT 0,
  is_starred   SMALLINT NOT NULL DEFAULT 0,
  read_at      BIGINT NOT NULL DEFAULT 0, -- or when a read one was last starred or unstarred
  change_seq   BIGINT NOT NULL,
  content_hash BIGINT NOT NULL,
  guid         TEXT NOT NULL,
  url          TEXT NOT NULL,
  title        TEXT NOT NULL,
  author       TEXT NOT NULL,
  excerpt      TEXT NOT NULL,
  image_url    TEXT NOT NULL
);
-- An index entry may not be longer than about 2,700 bytes, but an id from a feed can be.
CREATE UNIQUE INDEX articles_guid ON articles (feed_id, md5(guid));
CREATE INDEX articles_newest ON articles (user_id, published_at, id);
CREATE INDEX articles_unread ON articles (user_id, published_at, id) WHERE is_read = 0;
CREATE INDEX articles_starred ON articles (user_id, published_at, id) WHERE is_starred = 1;
CREATE INDEX articles_feed ON articles (feed_id, published_at, id);
CREATE INDEX articles_feed_unread ON articles (feed_id, published_at, id) WHERE is_read = 0;
CREATE INDEX articles_changes ON articles (user_id, change_seq, id);
CREATE INDEX articles_done ON articles (user_id, read_at) WHERE is_read = 1 AND is_starred = 0;

CREATE TABLE article_contents (
  article_id BIGINT PRIMARY KEY REFERENCES articles(id) ON DELETE CASCADE,
  html       TEXT NOT NULL
);

-- words comes from searchVector in postgres.go.
CREATE TABLE article_search (
  article_id BIGINT PRIMARY KEY REFERENCES articles(id) ON DELETE CASCADE,
  words      TSVECTOR NOT NULL
);
CREATE INDEX article_search_words ON article_search USING GIN (words);

-- Read articles that were removed to save space. They must not return while the
-- feed still lists them, and syncing clients have to hear about them.
CREATE TABLE removed_articles (
  feed_id    BIGINT NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
  guid       TEXT NOT NULL,
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  article_id BIGINT NOT NULL,
  change_seq BIGINT NOT NULL,
  seen_at    BIGINT NOT NULL -- when the feed last listed it
);
CREATE UNIQUE INDEX removed_articles_guid ON removed_articles (feed_id, md5(guid));
CREATE INDEX removed_articles_changes ON removed_articles (user_id, change_seq);

CREATE TABLE deleted_feeds (
  user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  change_seq BIGINT NOT NULL,
  feed_id    BIGINT NOT NULL,
  PRIMARY KEY (user_id, change_seq, feed_id)
);
