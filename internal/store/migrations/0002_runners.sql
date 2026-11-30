-- A runner is one `jove runner` process on a member's machine, named per user
-- (aisha/macbook). Its token is stored only as a SHA-256 hash.
CREATE TABLE runners (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (owner_id) ON DELETE CASCADE,
    name         TEXT    NOT NULL,
    agent        TEXT    NOT NULL,
    token_hash   BLOB    NOT NULL UNIQUE,
    created_at   INTEGER NOT NULL,
    last_seen_at INTEGER,
    UNIQUE (user_id, name)
);

-- The projects a runner has chosen to serve.
CREATE TABLE runner_projects (
    runner_id  INTEGER NOT NULL REFERENCES runners (id) ON DELETE CASCADE,
    project_id INTEGER NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    PRIMARY KEY (runner_id, project_id)
);

CREATE INDEX runner_projects_project ON runner_projects (project_id);

-- Each time a runner claims a task is an attempt. The running attempt holds
-- the task's lease; heartbeats push lease_expires_at forward.
CREATE TABLE task_attempts (
    id               INTEGER PRIMARY KEY,
    task_id          INTEGER NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number           INTEGER NOT NULL,
    runner_id        INTEGER NOT NULL REFERENCES runners (id),
    outcome          TEXT    NOT NULL DEFAULT 'running'
                             CHECK (outcome IN ('running', 'succeeded', 'failed', 'expired', 'released', 'canceled')),
    started_at       INTEGER NOT NULL,
    lease_expires_at INTEGER NOT NULL,
    ended_at         INTEGER,
    summary          TEXT    NOT NULL DEFAULT '',
    pr_url           TEXT    NOT NULL DEFAULT '',
    error            TEXT    NOT NULL DEFAULT '',
    UNIQUE (task_id, number)
);

CREATE INDEX task_attempts_running ON task_attempts (lease_expires_at) WHERE outcome = 'running';
CREATE INDEX task_attempts_runner ON task_attempts (runner_id) WHERE outcome = 'running';

ALTER TABLE tasks ADD COLUMN current_attempt_id INTEGER REFERENCES task_attempts (id);
-- Leases that ran out since the task was last queued by a person; the task
-- fails once this reaches the server's limit.
ALTER TABLE tasks ADD COLUMN lease_expiries INTEGER NOT NULL DEFAULT 0;

ALTER TABLE events ADD COLUMN runner_id INTEGER REFERENCES runners (id) ON DELETE SET NULL;
