-- Server-wide settings: the GitHub App's credentials and the one-time setup
-- code. Secret values are encrypted before they reach this table.
CREATE TABLE settings (
    key        TEXT    PRIMARY KEY,
    value      BLOB    NOT NULL,
    updated_at INTEGER NOT NULL
);

ALTER TABLE users ADD COLUMN github_login TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN avatar_url TEXT NOT NULL DEFAULT '';

-- GitHub user tokens, encrypted, for acting on GitHub as the person (for
-- example, creating a repository).
CREATE TABLE github_tokens (
    user_id            INTEGER PRIMARY KEY REFERENCES users (owner_id) ON DELETE CASCADE,
    access_token       BLOB    NOT NULL,
    access_expires_at  INTEGER,
    refresh_token      BLOB,
    refresh_expires_at INTEGER,
    updated_at         INTEGER NOT NULL
);

-- Browser sessions. The cookie carries a random token; only its hash is kept.
CREATE TABLE sessions (
    token_hash   BLOB    PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (owner_id) ON DELETE CASCADE,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL
);

CREATE INDEX sessions_user ON sessions (user_id);

-- Tokens for the CLI and runners, issued by `jove login`.
CREATE TABLE api_tokens (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (owner_id) ON DELETE CASCADE,
    name         TEXT    NOT NULL,
    token_hash   BLOB    NOT NULL UNIQUE,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    revoked_at   INTEGER
);

-- A `jove login` in progress: the CLI holds the device code, the person
-- types the user code at /activate.
CREATE TABLE device_logins (
    device_hash BLOB    PRIMARY KEY,
    user_code   TEXT    NOT NULL UNIQUE,
    client      TEXT    NOT NULL,
    user_id     INTEGER REFERENCES users (owner_id) ON DELETE CASCADE,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    approved_at INTEGER,
    denied_at   INTEGER,
    redeemed_at INTEGER
);

-- Whoever created the group holds it until they hand it on.
ALTER TABLE groups ADD COLUMN primary_owner_id INTEGER REFERENCES users (owner_id);

UPDATE groups SET primary_owner_id = created_by;
