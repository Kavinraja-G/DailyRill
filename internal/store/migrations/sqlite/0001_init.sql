-- Times are Unix seconds. Every row belongs to one user, directly or through its feed.

CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL) WITHOUT ROWID;
-- change_seq grows with every change to articles; /changes uses it as its cursor.
INSERT INTO meta VALUES ('change_seq', 0);

CREATE TABLE users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL DEFAULT '',
  is_admin      INTEGER NOT NULL DEFAULT 0,
  disabled      INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  settings      TEXT NOT NULL DEFAULT '{}', -- JSON; only what the user changed
  passkey_handle BLOB -- random; how passkeys know the user
);

CREATE TABLE identities (
  issuer  TEXT NOT NULL,
  subject TEXT NOT NULL,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  PRIMARY KEY (issuer, subject)
) WITHOUT ROWID;
CREATE INDEX identities_user ON identities(user_id);

-- A login replaces the session that the browser had, so created_at also says
-- when the person last proved who they are.
CREATE TABLE sessions (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  token_hash   BLOB NOT NULL UNIQUE,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL, -- to the hour
  browser      TEXT NOT NULL,
  address      TEXT NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE INDEX sessions_expiry ON sessions(expires_at);

-- Second factors. The secret of an authenticator app is locked with a key that is
-- not in the database. last_step is the time of the last code, so that none works twice.
CREATE TABLE app_codes (
  user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  secret     TEXT NOT NULL,
  last_step  INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE passkeys (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id BLOB NOT NULL UNIQUE,
  credential    TEXT NOT NULL, -- JSON with the public key
  name          TEXT NOT NULL,
  created_at    INTEGER NOT NULL,
  last_used_at  INTEGER
);
CREATE INDEX passkeys_user ON passkeys(user_id);

CREATE TABLE recovery_codes (
  user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash TEXT NOT NULL,
  PRIMARY KEY (user_id, code_hash)
) WITHOUT ROWID;

-- Failed logins, by a digest of who tries.
CREATE TABLE login_attempts (
  key           TEXT PRIMARY KEY,
  failures      INTEGER NOT NULL,
  blocked_until INTEGER NOT NULL DEFAULT 0,
  forget_at     INTEGER NOT NULL
);
CREATE INDEX login_attempts_forget ON login_attempts(forget_at);

-- What one request starts and a later one finishes, such as a login through OIDC.
-- key is a digest of what the browser knows. user_id is 0 if that is not known yet.
CREATE TABLE pending (
  key        TEXT PRIMARY KEY,
  kind       TEXT NOT NULL,
  user_id    INTEGER NOT NULL,
  data       TEXT NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE INDEX pending_expiry ON pending(kind, expires_at);
CREATE INDEX pending_user ON pending(user_id);

CREATE TABLE folders (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  parent_id INTEGER REFERENCES folders(id),
  name      TEXT NOT NULL
);
CREATE INDEX folders_user ON folders(user_id);
CREATE INDEX folders_parent ON folders(parent_id);

CREATE TABLE feeds (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  folder_id     INTEGER REFERENCES folders(id),
  url           TEXT NOT NULL,
  site_url      TEXT NOT NULL DEFAULT '',
  feed_title    TEXT NOT NULL DEFAULT '',
  custom_title  TEXT NOT NULL DEFAULT '',
  etag          TEXT NOT NULL DEFAULT '',
  last_modified TEXT NOT NULL DEFAULT '',
  last_fetch_at INTEGER,
  next_fetch_at INTEGER NOT NULL DEFAULT 0,
  error_count   INTEGER NOT NULL DEFAULT 0,
  last_error    TEXT NOT NULL DEFAULT '',
  icon            TEXT NOT NULL DEFAULT '',
  icon_checked_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE (user_id, url)
);
CREATE INDEX feeds_due ON feeds(next_fetch_at);
CREATE INDEX feeds_folder ON feeds(folder_id);

CREATE TABLE feed_icons (
  feed_id      INTEGER PRIMARY KEY REFERENCES feeds(id) ON DELETE CASCADE,
  content_type TEXT NOT NULL,
  data         BLOB NOT NULL
);

CREATE TABLE articles (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  feed_id      INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
  published_at INTEGER NOT NULL,
  is_read      INTEGER NOT NULL DEFAULT 0,
  is_starred   INTEGER NOT NULL DEFAULT 0,
  read_at      INTEGER NOT NULL DEFAULT 0, -- or when a read one was last starred or unstarred
  change_seq   INTEGER NOT NULL,
  content_hash INTEGER NOT NULL,
  guid         TEXT NOT NULL,
  url          TEXT NOT NULL,
  title        TEXT NOT NULL,
  author       TEXT NOT NULL,
  excerpt      TEXT NOT NULL,
  image_url    TEXT NOT NULL,
  UNIQUE (feed_id, guid)
);
CREATE INDEX articles_newest ON articles(user_id, published_at, id);
CREATE INDEX articles_unread ON articles(user_id, published_at, id) WHERE is_read = 0;
CREATE INDEX articles_starred ON articles(user_id, published_at, id) WHERE is_starred = 1;
CREATE INDEX articles_feed ON articles(feed_id, published_at, id);
CREATE INDEX articles_feed_unread ON articles(feed_id, published_at, id) WHERE is_read = 0;
CREATE INDEX articles_changes ON articles(user_id, change_seq, id);
CREATE INDEX articles_done ON articles(user_id, read_at) WHERE is_read = 1 AND is_starred = 0;

-- Kept apart so that marking articles read never rewrites their full text.
CREATE TABLE article_contents (
  article_id INTEGER PRIMARY KEY REFERENCES articles(id) ON DELETE CASCADE,
  html       TEXT NOT NULL
);

-- Index only: the text itself is not stored a second time. rowid = articles.id.
-- The text arrives already split and simplified; see search.go.
CREATE VIRTUAL TABLE article_search USING fts5(
  title, author, body,
  content = '', contentless_delete = 1, tokenize = "unicode61 remove_diacritics 2"
);
CREATE TRIGGER articles_search_delete AFTER DELETE ON articles BEGIN
  DELETE FROM article_search WHERE rowid = old.id;
END;

-- Read articles that were removed to save space. They must not return while the
-- feed still lists them, and syncing clients have to hear about them.
CREATE TABLE removed_articles (
  feed_id    INTEGER NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
  guid       TEXT NOT NULL,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  article_id INTEGER NOT NULL,
  change_seq INTEGER NOT NULL,
  seen_at    INTEGER NOT NULL, -- when the feed last listed it
  PRIMARY KEY (feed_id, guid)
) WITHOUT ROWID;
CREATE INDEX removed_articles_changes ON removed_articles(user_id, change_seq);

CREATE TABLE deleted_feeds (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  change_seq INTEGER NOT NULL,
  feed_id    INTEGER NOT NULL,
  PRIMARY KEY (user_id, change_seq, feed_id)
) WITHOUT ROWID;
