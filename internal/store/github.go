package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"jove.run/jove/internal/api"
)

// Installation is a place the jove GitHub App is installed.
type Installation struct {
	ID                  int64
	Account             string
	AccountID           int64
	AccountType         string
	RepositorySelection string
	Suspended           bool
}

func (in Installation) API() api.GitHubAccount {
	manage := fmt.Sprintf("https://github.com/settings/installations/%d", in.ID)
	if in.AccountType == "Organization" {
		manage = fmt.Sprintf("https://github.com/organizations/%s/settings/installations/%d", in.Account, in.ID)
	}
	return api.GitHubAccount{
		InstallationID: in.ID, Account: in.Account, AccountType: in.AccountType,
		RepositorySelection: in.RepositorySelection, ManageURL: manage,
	}
}

func (s *Store) UpsertInstallation(ctx context.Context, in Installation) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO github_installations (id, account_login, account_id, account_type, repository_selection, suspended, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			account_login = excluded.account_login, account_id = excluded.account_id, account_type = excluded.account_type,
			repository_selection = excluded.repository_selection, suspended = excluded.suspended, updated_at = excluded.updated_at`,
		in.ID, in.Account, in.AccountID, in.AccountType, in.RepositorySelection, in.Suspended, s.now().UnixMilli())
	return err
}

// DeleteInstallation forgets an uninstalled App; groups and projects that
// used it lose the link.
func (s *Store) DeleteInstallation(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM github_installations WHERE id = ?`, id)
	return err
}

// GitHubTokens returns a person's sealed GitHub tokens.
func (s *Store) GitHubTokens(ctx context.Context, userID int64) (SealedTokens, string, error) {
	var t SealedTokens
	var login string
	var accessExp, refreshExp sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT t.access_token, t.access_expires_at, t.refresh_token, t.refresh_expires_at, u.github_login
		FROM github_tokens t JOIN users u ON u.owner_id = t.user_id
		WHERE t.user_id = ?`, userID).Scan(&t.Access, &accessExp, &t.Refresh, &refreshExp, &login)
	if errors.Is(err, sql.ErrNoRows) {
		return t, "", errorf(ErrForbidden, "sign in with GitHub to use repositories")
	}
	if accessExp.Valid {
		t.AccessExpiresAt = msTime(accessExp.Int64)
	}
	if refreshExp.Valid {
		t.RefreshExpiresAt = msTime(refreshExp.Int64)
	}
	return t, login, err
}

func (s *Store) PutGitHubTokens(ctx context.Context, userID int64, t SealedTokens) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE github_tokens SET access_token = ?, access_expires_at = ?, refresh_token = ?, refresh_expires_at = ?, updated_at = ?
		WHERE user_id = ?`,
		t.Access, nullTime(t.AccessExpiresAt), t.Refresh, nullTime(t.RefreshExpiresAt), s.now().UnixMilli(), userID)
	return err
}

// LinkGroupGitHub sets the GitHub account a group's repositories live in.
// Owners only; the caller checks the person can manage that installation.
func (s *Store) LinkGroupGitHub(ctx context.Context, actor User, group string, installationID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		id, role, err := groupRole(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		if role != api.RoleOwner {
			return errorf(ErrForbidden, "only owners of %s can connect GitHub", group)
		}
		res, err := tx.ExecContext(ctx, `UPDATE groups SET github_installation_id = ? WHERE owner_id = ? AND EXISTS (SELECT 1 FROM github_installations WHERE id = ?)`, installationID, id, installationID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errorf(ErrNotFound, "unknown GitHub installation %d", installationID)
		}
		return s.event(ctx, tx, actor.ID, "group.github_linked", eventRefs{owner: id})
	})
}

func (s *Store) UnlinkGroupGitHub(ctx context.Context, actor User, group string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		id, role, err := groupRole(ctx, tx, actor, group)
		if err != nil {
			return err
		}
		if role != api.RoleOwner {
			return errorf(ErrForbidden, "only owners of %s can disconnect GitHub", group)
		}
		_, err = tx.ExecContext(ctx, `UPDATE groups SET github_installation_id = NULL WHERE owner_id = ?`, id)
		return err
	})
}

// GroupGitHub returns the installation linked to a group, if any, and the
// actor's role in the group.
func (s *Store) GroupGitHub(ctx context.Context, actor User, group string) (*Installation, string, error) {
	id, role, err := groupRole(ctx, s.db, actor, group)
	if err != nil {
		return nil, "", err
	}
	in, err := s.installationFor(ctx, `SELECT github_installation_id FROM groups WHERE owner_id = ?`, id)
	return in, role, err
}

func (s *Store) installationFor(ctx context.Context, idQuery string, arg any) (*Installation, error) {
	var in Installation
	err := s.db.QueryRowContext(ctx, `
		SELECT i.id, i.account_login, i.account_id, i.account_type, i.repository_selection, i.suspended
		FROM github_installations i WHERE i.id = (`+idQuery+`)`, arg).
		Scan(&in.ID, &in.Account, &in.AccountID, &in.AccountType, &in.RepositorySelection, &in.Suspended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &in, nil
}

// ProjectRepo is the repository a project is connected to.
type ProjectRepo struct {
	ID             int64
	FullName       string
	HTMLURL        string
	InstallationID int64
}

// SetProjectRepo connects a project to a GitHub repository. Owners and
// maintainers only.
func (s *Store) SetProjectRepo(ctx context.Context, actor User, owner, project string, repo ProjectRepo) (api.Project, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		if !canManageProjects(p.role) {
			return errorf(ErrForbidden, "only owners and maintainers of %s can change its repository", owner)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE projects SET github_repo_id = ?, github_repo = ?, repo_url = ?, github_installation_id = ? WHERE id = ?`,
			repo.ID, repo.FullName, repo.HTMLURL, repo.InstallationID, p.id); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "project.repo_connected", eventRefs{project: p.id})
	})
	if err != nil {
		return api.Project{}, err
	}
	return s.getProject(ctx, owner, project)
}

func (s *Store) getProject(ctx context.Context, owner, name string) (api.Project, error) {
	var p api.Project
	var created int64
	err := s.db.QueryRowContext(ctx, `
		SELECT o.handle, p.name, p.repo_url, p.github_repo, p.created_at
		FROM projects p JOIN owners o ON o.id = p.owner_id WHERE o.handle = ? AND p.name = ?`, owner, name).
		Scan(&p.Owner, &p.Name, &p.RepoURL, &p.GitHubRepo, &created)
	p.CreatedAt = msTime(created)
	return p, err
}

// groupRole is roleIn for groups only.
func groupRole(ctx context.Context, q querier, actor User, group string) (int64, string, error) {
	id, role, err := roleIn(ctx, q, actor, group)
	if err != nil {
		return 0, "", err
	}
	var isGroup int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE owner_id = ?`, id).Scan(&isGroup); err != nil {
		return 0, "", err
	}
	if isGroup == 0 {
		return 0, "", errorf(ErrInvalid, "%s is a person; connect repositories to group projects", group)
	}
	return id, role, nil
}
