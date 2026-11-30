-- Users and groups share one namespace of handles (jove.run/<handle>).
CREATE TABLE owners (
    id           INTEGER PRIMARY KEY,
    handle       TEXT    NOT NULL UNIQUE,
    kind         TEXT    NOT NULL CHECK (kind IN ('user', 'group')),
    display_name TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL -- unix milliseconds, like every timestamp here
);

CREATE TABLE users (
    owner_id  INTEGER PRIMARY KEY REFERENCES owners (id) ON DELETE CASCADE,
    github_id INTEGER UNIQUE, -- set once GitHub sign-in lands
    email     TEXT
);

CREATE TABLE groups (
    owner_id    INTEGER PRIMARY KEY REFERENCES owners (id) ON DELETE CASCADE,
    visibility  TEXT    NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'public')),
    join_policy TEXT    NOT NULL DEFAULT 'invite' CHECK (join_policy IN ('invite', 'request', 'open')),
    created_by  INTEGER NOT NULL REFERENCES users (owner_id)
);

CREATE TABLE memberships (
    group_id   INTEGER NOT NULL REFERENCES groups (owner_id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users (owner_id) ON DELETE CASCADE,
    role       TEXT    NOT NULL CHECK (role IN ('owner', 'maintainer', 'member', 'contributor', 'requester')),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (group_id, user_id)
);

CREATE INDEX memberships_user ON memberships (user_id);

CREATE TABLE projects (
    id               INTEGER PRIMARY KEY,
    owner_id         INTEGER NOT NULL REFERENCES owners (id) ON DELETE CASCADE,
    name             TEXT    NOT NULL,
    repo_url         TEXT    NOT NULL DEFAULT '',
    next_task_number INTEGER NOT NULL DEFAULT 1,
    created_by       INTEGER NOT NULL REFERENCES users (owner_id),
    created_at       INTEGER NOT NULL,
    UNIQUE (owner_id, name)
);

CREATE TABLE tasks (
    id         INTEGER PRIMARY KEY,
    project_id INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number     INTEGER NOT NULL, -- per project: recipe-app#1, #2, ...
    title      TEXT    NOT NULL,
    spec       TEXT    NOT NULL DEFAULT '',
    tags       TEXT    NOT NULL DEFAULT '[]', -- JSON array of strings
    priority   TEXT    NOT NULL DEFAULT 'normal' CHECK (priority IN ('low', 'normal', 'high')),
    status     TEXT    NOT NULL DEFAULT 'queued'
                       CHECK (status IN ('queued', 'running', 'review', 'done', 'failed', 'canceled')),
    created_by INTEGER NOT NULL REFERENCES users (owner_id),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    UNIQUE (project_id, number)
);

CREATE INDEX tasks_project_status ON tasks (project_id, status);

-- Append-only record of who did what. Feeds task history now, the audit log later.
CREATE TABLE events (
    id         INTEGER PRIMARY KEY,
    at         INTEGER NOT NULL,
    actor_id   INTEGER REFERENCES users (owner_id),
    kind       TEXT    NOT NULL, -- group.created, project.created, task.created, ...
    owner_id   INTEGER REFERENCES owners (id) ON DELETE CASCADE,
    project_id INTEGER REFERENCES projects (id) ON DELETE CASCADE,
    task_id    INTEGER REFERENCES tasks (id) ON DELETE CASCADE
);

CREATE INDEX events_task ON events (task_id, id);
