-- Where the jove GitHub App is installed (GitHub's installation ids).
CREATE TABLE github_installations (
    id                   INTEGER PRIMARY KEY,
    account_login        TEXT    NOT NULL,
    account_id           INTEGER NOT NULL,
    account_type         TEXT    NOT NULL, -- User or Organization
    repository_selection TEXT    NOT NULL DEFAULT 'selected',
    suspended            INTEGER NOT NULL DEFAULT 0,
    updated_at           INTEGER NOT NULL
);

-- The GitHub account or org a group's repositories live in.
ALTER TABLE groups ADD COLUMN github_installation_id INTEGER REFERENCES github_installations (id) ON DELETE SET NULL;

-- The repository a project works on.
ALTER TABLE projects ADD COLUMN github_repo_id INTEGER;
ALTER TABLE projects ADD COLUMN github_repo TEXT NOT NULL DEFAULT ''; -- owner/name
ALTER TABLE projects ADD COLUMN github_installation_id INTEGER REFERENCES github_installations (id) ON DELETE SET NULL;
