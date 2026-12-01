-- How each runner confines its agent to a task, as it reported when it
-- registered: 'none', 'seatbelt' (macOS) or 'bubblewrap' (Linux). Runners
-- that registered before runners reported it count as 'none'. A task in a
-- public group goes only to a runner with a sandbox, or to one whose owner
-- started it with --unsafe-no-sandbox.
ALTER TABLE runners ADD COLUMN sandbox TEXT NOT NULL DEFAULT 'none';
ALTER TABLE runners ADD COLUMN unsafe_no_sandbox INTEGER NOT NULL DEFAULT 0;
