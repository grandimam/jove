-- Invite links. Anyone holding the link can join the group with its role
-- until it expires, runs out of uses or is revoked. The link carries a random
-- code; only its SHA-256 hash is kept, like API tokens.
CREATE TABLE invites (
    id         INTEGER PRIMARY KEY,
    group_id   INTEGER NOT NULL REFERENCES groups (owner_id) ON DELETE CASCADE,
    code_hash  BLOB    NOT NULL UNIQUE,
    role       TEXT    NOT NULL CHECK (role IN ('maintainer', 'member', 'contributor', 'requester')),
    created_by INTEGER NOT NULL REFERENCES users (owner_id),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    max_uses   INTEGER, -- NULL means no limit
    uses       INTEGER NOT NULL DEFAULT 0,
    revoked_at INTEGER
);

CREATE INDEX invites_group ON invites (group_id);

-- Who a membership event was about (the person promoted or removed), and
-- what changed, as JSON: {"from":"member","to":"maintainer"}.
ALTER TABLE events ADD COLUMN subject_id INTEGER REFERENCES users (owner_id);
ALTER TABLE events ADD COLUMN detail TEXT NOT NULL DEFAULT '';
