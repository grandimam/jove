// Package client is a typed client for the jove HTTP API.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jove.run/jove/internal/api"
)

// Requests without a deadline of their own give up after this long.
const defaultTimeout = 30 * time.Second

type Client struct {
	base  string
	token string // sent as a bearer token: a CLI token (jt_) or a runner token (jr_)
	http  *http.Client
}

func New(baseURL string) *Client {
	return &Client{base: strings.TrimRight(baseURL, "/"), http: &http.Client{}}
}

// WithToken returns a client that authenticates with token: a CLI token
// from `jove login`, or a runner's own token.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.token = token
	return &cp
}

// Server is the base URL the client talks to.
func (c *Client) Server() string { return c.base }

// Error is a non-2xx response from the server.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// HasCode reports whether err is a server error with this code.
func HasCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// UnreachableError means the request never got a response.
type UnreachableError struct {
	Server string
	Err    error
}

func (e *UnreachableError) Error() string {
	return fmt.Sprintf("can't reach the jove server at %s: %v", e.Server, e.Err)
}

func (e *UnreachableError) Unwrap() error { return e.Err }

func (c *Client) Health(ctx context.Context) (api.Health, error) {
	var h api.Health
	return h, c.do(ctx, http.MethodGet, "/v1/health", nil, &h)
}

func (c *Client) Me(ctx context.Context) (api.Me, error) {
	var m api.Me
	return m, c.do(ctx, http.MethodGet, "/v1/me", nil, &m)
}

// StartLogin begins `jove login`.
func (c *Client) StartLogin(ctx context.Context, clientName string) (api.DeviceStart, error) {
	var d api.DeviceStart
	return d, c.do(ctx, http.MethodPost, "/v1/auth/device", api.DeviceStartRequest{Client: clientName}, &d)
}

// FinishLogin polls for the token once the login is approved. Until then it
// returns an *Error with Code api.CodePending.
func (c *Client) FinishLogin(ctx context.Context, deviceCode string) (api.DeviceToken, error) {
	var t api.DeviceToken
	return t, c.do(ctx, http.MethodPost, "/v1/auth/device/token", api.DeviceTokenRequest{DeviceCode: deviceCode}, &t)
}

// Logout signs out the client's CLI token.
func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/v1/auth/token", nil, nil)
}

func (c *Client) CreateGroup(ctx context.Context, req api.CreateGroupRequest) (api.Group, error) {
	var g api.Group
	return g, c.do(ctx, http.MethodPost, "/v1/groups", req, &g)
}

func (c *Client) ListGroups(ctx context.Context) ([]api.Group, error) {
	var groups []api.Group
	return groups, c.do(ctx, http.MethodGet, "/v1/groups", nil, &groups)
}

func (c *Client) CreateProject(ctx context.Context, req api.CreateProjectRequest) (api.Project, error) {
	var p api.Project
	return p, c.do(ctx, http.MethodPost, "/v1/projects", req, &p)
}

// ListProjects lists projects under owner, or all visible projects if owner is "".
func (c *Client) ListProjects(ctx context.Context, owner string) ([]api.Project, error) {
	path := "/v1/projects"
	if owner != "" {
		path += "?owner=" + url.QueryEscape(owner)
	}
	var projects []api.Project
	return projects, c.do(ctx, http.MethodGet, path, nil, &projects)
}

func (c *Client) CreateTask(ctx context.Context, owner, project string, req api.CreateTaskRequest) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, tasksPath(owner, project), req, &t)
}

// ListTasks lists a project's tasks, filtered by status unless status is "".
func (c *Client) ListTasks(ctx context.Context, owner, project, status string) ([]api.Task, error) {
	path := tasksPath(owner, project)
	if status != "" {
		path += "?status=" + url.QueryEscape(status)
	}
	var tasks []api.Task
	return tasks, c.do(ctx, http.MethodGet, path, nil, &tasks)
}

func (c *Client) GetTask(ctx context.Context, owner, project string, number int64) (api.TaskDetail, error) {
	var t api.TaskDetail
	return t, c.do(ctx, http.MethodGet, taskPath(owner, project, number), nil, &t)
}

func (c *Client) CancelTask(ctx context.Context, owner, project string, number int64) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, taskPath(owner, project, number)+"/cancel", nil, &t)
}

func (c *Client) RetryTask(ctx context.Context, owner, project string, number int64) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, taskPath(owner, project, number)+"/retry", nil, &t)
}

// ProjectRunners lists every runner serving a project.
func (c *Client) ProjectRunners(ctx context.Context, owner, project string) ([]api.Runner, error) {
	var runners []api.Runner
	path := "/v1/projects/" + url.PathEscape(owner) + "/" + url.PathEscape(project) + "/runners"
	return runners, c.do(ctx, http.MethodGet, path, nil, &runners)
}

// Insights returns stats for owner's projects, or one project if project != "".
func (c *Client) Insights(ctx context.Context, owner, project string, days int) (api.Insights, error) {
	path := "/v1/insights/" + url.PathEscape(owner)
	if project != "" {
		path += "/" + url.PathEscape(project)
	}
	var in api.Insights
	return in, c.do(ctx, http.MethodGet, path+"?days="+strconv.Itoa(days), nil, &in)
}

func (c *Client) RegisterRunner(ctx context.Context, req api.RegisterRunnerRequest) (api.RegisterRunnerResponse, error) {
	var resp api.RegisterRunnerResponse
	return resp, c.do(ctx, http.MethodPost, "/v1/runners", req, &resp)
}

// ListRunners lists your own runners.
func (c *Client) ListRunners(ctx context.Context) ([]api.Runner, error) {
	var runners []api.Runner
	return runners, c.do(ctx, http.MethodGet, "/v1/runners", nil, &runners)
}

// NextTask asks for work, letting the server hold the request open for up to
// wait. It reports false if no task came up in that time. Needs a runner token.
func (c *Client) NextTask(ctx context.Context, wait time.Duration) (api.Claim, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, wait+15*time.Second)
	defer cancel()
	var claim api.Claim
	status, err := c.send(ctx, http.MethodGet, "/v1/runner/next-task?wait="+url.QueryEscape(wait.String()), nil, &claim)
	return claim, err == nil && status == http.StatusOK, err
}

func (c *Client) Heartbeat(ctx context.Context, attemptID int64) (api.Lease, error) {
	var l api.Lease
	return l, c.do(ctx, http.MethodPost, attemptPath(attemptID, "heartbeat"), struct{}{}, &l)
}

func (c *Client) CompleteAttempt(ctx context.Context, attemptID int64, req api.CompleteRequest) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, attemptPath(attemptID, "done"), req, &t)
}

func (c *Client) FailAttempt(ctx context.Context, attemptID int64, req api.FailRequest) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, attemptPath(attemptID, "fail"), req, &t)
}

func (c *Client) ReleaseAttempt(ctx context.Context, attemptID int64, req api.ReleaseRequest) (api.Task, error) {
	var t api.Task
	return t, c.do(ctx, http.MethodPost, attemptPath(attemptID, "release"), req, &t)
}

func attemptPath(id int64, action string) string {
	return "/v1/runner/attempts/" + strconv.FormatInt(id, 10) + "/" + action
}

func tasksPath(owner, project string) string {
	return "/v1/projects/" + url.PathEscape(owner) + "/" + url.PathEscape(project) + "/tasks"
}

func taskPath(owner, project string, number int64) string {
	return tasksPath(owner, project) + "/" + strconv.FormatInt(number, 10)
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	_, err := c.send(ctx, method, path, in, out)
	return err
}

// send makes a request and decodes a 200/201 body into out. It returns the
// status code so callers can tell 204 No Content apart.
func (c *Client) send(ctx context.Context, method, path string, in, out any) (int, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, &UnreachableError{Server: c.base, Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		var e api.ErrorResponse
		if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error.Message == "" {
			return resp.StatusCode, &Error{Status: resp.StatusCode, Code: "unknown", Message: fmt.Sprintf("server returned %s", resp.Status)}
		}
		return resp.StatusCode, &Error{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("decoding %s %s response: %w", method, path, err)
	}
	return resp.StatusCode, nil
}
