-- The repository a runner was given read access to when it claimed the task.
-- jove opens the attempt's pull request there, even if the project has
-- since been connected to another repository.
ALTER TABLE task_attempts ADD COLUMN github_repo_id INTEGER;
ALTER TABLE task_attempts ADD COLUMN github_repo TEXT NOT NULL DEFAULT ''; -- owner/name
ALTER TABLE task_attempts ADD COLUMN github_installation_id INTEGER;

-- What the agent changed: the commit it started from, and a unified diff for
-- review in jove. Only the diff's first 512 KiB are kept (diff_truncated);
-- the pull request has all of it.
ALTER TABLE task_attempts ADD COLUMN base_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE task_attempts ADD COLUMN diff TEXT NOT NULL DEFAULT '';
ALTER TABLE task_attempts ADD COLUMN diff_truncated INTEGER NOT NULL DEFAULT 0;

-- The pull request jove opens with the attempt's changes. pr_url (from
-- 0002) holds its link once it's open. '' means the attempt has none.
ALTER TABLE task_attempts ADD COLUMN pr_state TEXT NOT NULL DEFAULT ''
    CHECK (pr_state IN ('', 'opening', 'open', 'merged', 'closed', 'failed'));
ALTER TABLE task_attempts ADD COLUMN pr_number INTEGER;
ALTER TABLE task_attempts ADD COLUMN pr_branch TEXT NOT NULL DEFAULT '';
ALTER TABLE task_attempts ADD COLUMN pr_error TEXT NOT NULL DEFAULT '';

-- The publisher's queue, and webhook lookups by repository and number.
CREATE INDEX task_attempts_pr_opening ON task_attempts (id) WHERE pr_state = 'opening';
CREATE INDEX task_attempts_pr ON task_attempts (github_repo_id, pr_number) WHERE pr_number IS NOT NULL;

-- The files an attempt changed, kept until its pull request is open (or jove
-- gives up on it). content is the whole new file; deleted files have none.
CREATE TABLE attempt_files (
    attempt_id INTEGER NOT NULL REFERENCES task_attempts (id) ON DELETE CASCADE,
    path       TEXT    NOT NULL,
    mode       TEXT    NOT NULL DEFAULT '', -- 100644 or 100755; '' when deleted
    content    BLOB,
    deleted    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (attempt_id, path)
);
