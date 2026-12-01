package client

import (
	"context"
	"net/http"
	"strconv"

	"jove.run/jove/internal/api"
)

// Comment adds a markdown comment to a task.
func (c *Client) Comment(ctx context.Context, owner, project string, number int64, body string) (api.TaskComment, error) {
	var tc api.TaskComment
	return tc, c.do(ctx, http.MethodPost, taskPath(owner, project, number)+"/comments", api.CommentRequest{Body: body}, &tc)
}

// EditComment replaces the text of your own comment.
func (c *Client) EditComment(ctx context.Context, owner, project string, number, id int64, body string) (api.TaskComment, error) {
	var tc api.TaskComment
	return tc, c.do(ctx, http.MethodPatch, commentPath(owner, project, number, id), api.CommentRequest{Body: body}, &tc)
}

func (c *Client) DeleteComment(ctx context.Context, owner, project string, number, id int64) error {
	return c.do(ctx, http.MethodDelete, commentPath(owner, project, number, id), nil, nil)
}

// ApproveTask accepts the work on a task in review, marking it done.
func (c *Client) ApproveTask(ctx context.Context, owner, project string, number int64) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, taskPath(owner, project, number)+"/approve", nil, &t)
}

// RequestChanges sends a task in review back to the queue with feedback for
// the next attempt.
func (c *Client) RequestChanges(ctx context.Context, owner, project string, number int64, feedback string) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, taskPath(owner, project, number)+"/request-changes", api.CommentRequest{Body: feedback}, &t)
}

func commentPath(owner, project string, number, id int64) string {
	return taskPath(owner, project, number) + "/comments/" + strconv.FormatInt(id, 10)
}
