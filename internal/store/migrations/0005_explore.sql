-- A line about the group, shown in Explore and on its overview.
ALTER TABLE groups ADD COLUMN description TEXT NOT NULL DEFAULT '';

CREATE INDEX groups_visibility ON groups (visibility);
