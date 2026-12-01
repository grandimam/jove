package store

// Review: comments on tasks, and what people do with work that comes back
// from a runner, approving it or sending it back with feedback.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"jove.run/jove/internal/api"
)

// openPR reports whether a task has a pull request still in play. Merging it
// on GitHub, not approving it here, is what marks such a task done.
func openPR(pr *api.PullRequest) bool {
	return pr != nil && (pr.State == api.PROpening || pr.State == api.PROpen)
}

// canComment: members who can add tasks, and whoever created the task.
func canComment(actor User, role string, createdBy int64) bool {
	return actor.ID != 0 && (canAddTasks(role) || createdBy == actor.ID)
}

func normalizeComment(body, empty string) (string, error) {
	body = strings.TrimSpace(body)
	switch {
	case body == "":
		return "", errorf(ErrInvalid, "%s", empty)
	case utf8.RuneCountInString(body) > api.MaxCommentLen:
		return "", errorf(ErrInvalid, "comments are limited to %d characters", api.MaxCommentLen)
	}
	return body, nil
}

type taskRow struct {
	id, createdBy int64
	status        string
}

func findTask(ctx context.Context, q querier, p projectRow, number int64) (taskRow, error) {
	var t taskRow
	err := q.QueryRowContext(ctx, `SELECT id, created_by, status FROM tasks WHERE project_id = ? AND number = ?`,
		p.id, number).Scan(&t.id, &t.createdBy, &t.status)
	if errors.Is(err, sql.ErrNoRows) {
		return taskRow{}, errorf(ErrNotFound, "no task %s#%d", p.ref, number)
	}
	return t, err
}

const commentQuery = `
	SELECT c.id, o.handle, u.avatar_url, c.kind, c.body, c.attempt, c.created_at, c.edited_at
	FROM task_comments c
	JOIN owners o ON o.id = c.author_id
	JOIN users u ON u.owner_id = c.author_id`

func scanComment(row scanner, c *api.TaskComment) error {
	var created int64
	var edited sql.NullInt64
	if err := row.Scan(&c.ID, &c.Author, &c.AuthorAvatarURL, &c.Kind, &c.Body, &c.Attempt, &created, &edited); err != nil {
		return err
	}
	c.CreatedAt = msTime(created)
	if edited.Valid {
		t := msTime(edited.Int64)
		c.EditedAt = &t
	}
	return nil
}

func queryComments(ctx context.Context, q querier, where string, args ...any) ([]api.TaskComment, error) {
	rows, err := q.QueryContext(ctx, commentQuery+` WHERE `+where+` ORDER BY c.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	comments := []api.TaskComment{}
	for rows.Next() {
		var c api.TaskComment
		if err := scanComment(rows, &c); err != nil {
			return nil, err
		}
		comments = append(comments, c)
	}
	return comments, rows.Err()
}

// reviewDetail fills in the review side of GetTask: the task's comments, and
// what the actor may do with it.
func (s *Store) reviewDetail(ctx context.Context, actor User, p projectRow, taskID int64, d *api.TaskDetail) error {
	var createdBy int64
	if err := s.db.QueryRowContext(ctx, `SELECT created_by FROM tasks WHERE id = ?`, taskID).Scan(&createdBy); err != nil {
		return err
	}
	d.Can = api.TaskAbilities{
		Comment:  canComment(actor, p.role, createdBy),
		Review:   canAddTasks(p.role),
		Moderate: canManageProjects(p.role),
	}
	var err error
	d.Comments, err = queryComments(ctx, s.db, `c.task_id = ?`, taskID)
	return err
}

// claimFeedback returns the change requests a new attempt should address:
// those made since the task's last reviewed attempt, the latest earlier one
// that succeeded. Attempts that were released, expired or failed in between
// produced nothing to review, so the feedback carries over to the next one.
// Call it inside ClaimTask's transaction.
func claimFeedback(ctx context.Context, q querier, taskID int64, attempt int) ([]api.TaskComment, error) {
	return queryComments(ctx, q, `c.task_id = ? AND c.kind = 'change_request' AND c.attempt >= (
		SELECT COALESCE(MAX(number), 0) FROM task_attempts WHERE task_id = ? AND outcome = 'succeeded' AND number < ?)`,
		taskID, taskID, attempt)
}

func (s *Store) insertComment(ctx context.Context, tx *sql.Tx, actor User, taskID int64, kind, body string, attempt int) (int64, error) {
	res, err := tx.ExecContext(ctx,
		`INSERT INTO task_comments (task_id, author_id, kind, body, attempt, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		taskID, actor.ID, kind, body, attempt, s.now().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func commentByID(ctx context.Context, q querier, id int64) (api.TaskComment, error) {
	var c api.TaskComment
	err := scanComment(q.QueryRowContext(ctx, commentQuery+` WHERE c.id = ?`, id), &c)
	return c, err
}

// AddComment comments on a task. Members who can add tasks may comment, and
// so may the task's creator.
func (s *Store) AddComment(ctx context.Context, actor User, owner, project string, number int64, req api.CommentRequest) (api.TaskComment, error) {
	body, err := normalizeComment(req.Body, "a comment needs some text")
	if err != nil {
		return api.TaskComment{}, err
	}
	var c api.TaskComment
	err = s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		t, err := findTask(ctx, tx, p, number)
		if err != nil {
			return err
		}
		if !canComment(actor, p.role, t.createdBy) {
			return errorf(ErrForbidden, "your role in %s (%s) can't comment on tasks; ask a maintainer", owner, p.role)
		}
		id, err := s.insertComment(ctx, tx, actor, t.id, api.CommentNote, body, 0)
		if err != nil {
			return err
		}
		if err := s.event(ctx, tx, actor.ID, "task.commented", eventRefs{project: p.id, task: t.id}); err != nil {
			return err
		}
		c, err = commentByID(ctx, tx, id)
		return err
	})
	return c, err
}

// findComment loads a comment on the task and returns its author.
func findComment(ctx context.Context, q querier, t taskRow, id int64) (authorID int64, err error) {
	err = q.QueryRowContext(ctx, `SELECT author_id FROM task_comments WHERE id = ? AND task_id = ?`, id, t.id).Scan(&authorID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errorf(ErrNotFound, "no comment %d on this task", id)
	}
	return authorID, err
}

// EditComment changes a comment's text. Only its author may, and only while
// they can still comment.
func (s *Store) EditComment(ctx context.Context, actor User, owner, project string, number, id int64, req api.CommentRequest) (api.TaskComment, error) {
	body, err := normalizeComment(req.Body, "a comment needs some text; delete it instead")
	if err != nil {
		return api.TaskComment{}, err
	}
	var c api.TaskComment
	err = s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		t, err := findTask(ctx, tx, p, number)
		if err != nil {
			return err
		}
		authorID, err := findComment(ctx, tx, t, id)
		if err != nil {
			return err
		}
		if authorID != actor.ID {
			return errorf(ErrForbidden, "only a comment's author can edit it")
		}
		if !canComment(actor, p.role, t.createdBy) {
			return errorf(ErrForbidden, "your role in %s (%s) can't comment on tasks anymore", owner, p.role)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE task_comments SET body = ?, edited_at = ? WHERE id = ?`,
			body, s.now().UnixMilli(), id); err != nil {
			return err
		}
		c, err = commentByID(ctx, tx, id)
		return err
	})
	return c, err
}

// DeleteComment removes a comment. Its author may, and so may the owners and
// maintainers of the project's namespace.
func (s *Store) DeleteComment(ctx context.Context, actor User, owner, project string, number, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, actor, owner, project)
		if err != nil {
			return err
		}
		t, err := findTask(ctx, tx, p, number)
		if err != nil {
			return err
		}
		authorID, err := findComment(ctx, tx, t, id)
		if err != nil {
			return err
		}
		if actor.ID == 0 || (authorID != actor.ID && !canManageProjects(p.role)) {
			return errorf(ErrForbidden, "only a comment's author or an owner or maintainer of %s can delete it", owner)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_comments WHERE id = ?`, id); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "task.comment_deleted", eventRefs{project: p.id, task: t.id})
	})
}

// reviewable checks that the actor may review a task and that it's waiting
// for review. Members who can add tasks may review.
func reviewable(ctx context.Context, tx *sql.Tx, actor User, owner, project string, number int64) (projectRow, taskRow, error) {
	p, err := findProject(ctx, tx, actor, owner, project)
	if err != nil {
		return projectRow{}, taskRow{}, err
	}
	t, err := findTask(ctx, tx, p, number)
	if err != nil {
		return projectRow{}, taskRow{}, err
	}
	if !canAddTasks(p.role) {
		return projectRow{}, taskRow{}, errorf(ErrForbidden, "your role in %s (%s) can't review tasks; ask a maintainer", owner, p.role)
	}
	if t.status != api.StatusReview {
		return projectRow{}, taskRow{}, errorf(ErrConflict, "%s#%d is %s, not in review", p.ref, number, t.status)
	}
	return p, t, nil
}

// ApproveTask accepts the work on a task in review and marks it done. A task
// with an open pull request can't be approved here: merging the pull request
// is what marks it done.
func (s *Store) ApproveTask(ctx context.Context, actor User, owner, project string, number int64) (api.Task, error) {
	d, err := s.GetTask(ctx, actor, owner, project, number)
	if err != nil {
		return api.Task{}, err
	}
	return s.approve(ctx, actor, owner, project, d.Task)
}

// approve is ApproveTask for t, the task as GetTask loaded it, pull request
// and all.
func (s *Store) approve(ctx context.Context, actor User, owner, project string, t api.Task) (api.Task, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		p, row, err := reviewable(ctx, tx, actor, owner, project, t.Number)
		if err != nil {
			return err
		}
		if openPR(t.PR) {
			return errorf(ErrConflict, "%s#%d has an open pull request; merge it on GitHub to mark the task done", p.ref, t.Number)
		}
		id = row.id
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`,
			api.StatusDone, s.now().UnixMilli(), id); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "task.approved", eventRefs{project: p.id, task: id})
	})
	if err != nil {
		return api.Task{}, err
	}
	return s.taskByID(ctx, id)
}

// RequestChanges sends a task in review back to the queue with feedback,
// saved as a change-request comment. The next claim carries the feedback to
// the runner, and the task gets a fresh allowance of lease expiries. An open
// pull request is recorded as superseded, for the GitHub publisher to close.
func (s *Store) RequestChanges(ctx context.Context, actor User, owner, project string, number int64, req api.CommentRequest) (api.Task, error) {
	body, err := normalizeComment(req.Body, "say what should change")
	if err != nil {
		return api.Task{}, err
	}
	d, err := s.GetTask(ctx, actor, owner, project, number)
	if err != nil {
		return api.Task{}, err
	}
	return s.requestChanges(ctx, actor, owner, project, d.Task, body)
}

// requestChanges is RequestChanges for t, the task as GetTask loaded it.
func (s *Store) requestChanges(ctx context.Context, actor User, owner, project string, t api.Task, body string) (api.Task, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		p, row, err := reviewable(ctx, tx, actor, owner, project, t.Number)
		if err != nil {
			return err
		}
		id = row.id
		var attempt int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) FROM task_attempts WHERE task_id = ?`, id).Scan(&attempt); err != nil {
			return err
		}
		commentID, err := s.insertComment(ctx, tx, actor, id, api.CommentChangeRequest, body, attempt)
		if err != nil {
			return err
		}
		now := s.now().UnixMilli()
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET status = ?, lease_expiries = 0, updated_at = ? WHERE id = ?`,
			api.StatusQueued, now, id); err != nil {
			return err
		}
		if err := s.event(ctx, tx, actor.ID, "task.changes_requested", eventRefs{project: p.id, task: id}); err != nil {
			return err
		}
		if !openPR(t.PR) {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO superseded_prs (task_id, comment_id, number, url, branch, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, commentID, t.PR.Number, t.PR.URL, t.PR.Branch, now); err != nil {
			return err
		}
		return s.event(ctx, tx, actor.ID, "task.pr_superseded", eventRefs{project: p.id, task: id})
	})
	if err != nil {
		return api.Task{}, err
	}
	return s.taskByID(ctx, id)
}

// SupersededPR is a pull request left open when someone requested changes on
// its task. The next attempt opens a new one, so this one should be closed.
type SupersededPR struct {
	ID     int64
	TaskID int64
	Task   string // owner/name#number
	Number int
	URL    string
	Branch string
	At     time.Time
}

// SupersededPRs lists the superseded pull requests nobody has closed yet,
// oldest first.
func (s *Store) SupersededPRs(ctx context.Context) ([]SupersededPR, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT x.id, x.task_id, po.handle || '/' || p.name || '#' || t.number, x.number, x.url, x.branch, x.created_at
		FROM superseded_prs x
		JOIN tasks t ON t.id = x.task_id
		JOIN projects p ON p.id = t.project_id
		JOIN owners po ON po.id = p.owner_id
		WHERE x.closed_at IS NULL
		ORDER BY x.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var prs []SupersededPR
	for rows.Next() {
		var pr SupersededPR
		var at int64
		if err := rows.Scan(&pr.ID, &pr.TaskID, &pr.Task, &pr.Number, &pr.URL, &pr.Branch, &at); err != nil {
			return nil, err
		}
		pr.At = msTime(at)
		prs = append(prs, pr)
	}
	return prs, rows.Err()
}

// SupersededPRClosed records that a superseded pull request was closed on
// GitHub, so SupersededPRs stops listing it.
func (s *Store) SupersededPRClosed(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE superseded_prs SET closed_at = ? WHERE id = ? AND closed_at IS NULL`, s.now().UnixMilli(), id)
	return err
}
