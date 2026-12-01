-- What a runner takes on, declared by its owner when it starts. A runner with
-- tags takes only tasks sharing one of them, plus untagged tasks if
-- include_untagged is set. A cap of 0 means no cap; caps count over the last
-- 24 hours of attempts the runner started.
ALTER TABLE runners ADD COLUMN tags TEXT NOT NULL DEFAULT '[]'; -- JSON array of strings
ALTER TABLE runners ADD COLUMN include_untagged INTEGER NOT NULL DEFAULT 1;
ALTER TABLE runners ADD COLUMN max_tasks_per_day INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runners ADD COLUMN max_agent_minutes_per_day INTEGER NOT NULL DEFAULT 0;

-- How many tasks one requester may have queued at once in each of the
-- group's projects; 0 means no limit.
ALTER TABLE groups ADD COLUMN max_queued_per_requester INTEGER NOT NULL DEFAULT 0;

-- Caps look at a runner's recent attempts; turn-taking looks at each
-- requester's tasks in a project.
CREATE INDEX task_attempts_runner_started ON task_attempts (runner_id, started_at);
CREATE INDEX tasks_project_creator ON tasks (project_id, created_by, status);
