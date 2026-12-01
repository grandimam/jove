-- Comments on tasks, in markdown. A change request is the feedback someone
-- wrote when sending a task in review back to the queue; the next attempt's
-- runner gets it with its claim.
CREATE TABLE task_comments (
    id         INTEGER PRIMARY KEY,
    task_id    INTEGER NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    author_id  INTEGER NOT NULL REFERENCES users (owner_id),
    kind       TEXT    NOT NULL DEFAULT 'comment' CHECK (kind IN ('comment', 'change_request')),
    body       TEXT    NOT NULL,
    attempt    INTEGER NOT NULL DEFAULT 0, -- change requests: the attempt whose work they asked to change
    created_at INTEGER NOT NULL,
    edited_at  INTEGER
);

CREATE INDEX task_comments_task ON task_comments (task_id, id);

-- Pull requests left behind when someone requested changes: the next attempt
-- opens a new one. The GitHub publisher closes these and sets closed_at.
CREATE TABLE superseded_prs (
    id         INTEGER PRIMARY KEY,
    task_id    INTEGER NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    comment_id INTEGER REFERENCES task_comments (id) ON DELETE SET NULL, -- the change request
    number     INTEGER NOT NULL DEFAULT 0,
    url        TEXT    NOT NULL DEFAULT '',
    branch     TEXT    NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    closed_at  INTEGER
);

CREATE INDEX superseded_prs_open ON superseded_prs (id) WHERE closed_at IS NULL;
