package store

// Public groups let anyone who joins write tasks, and a task drives the
// member's coding agent, which has a shell. So a task in a public group goes
// only to a runner that confines its agent in a sandbox (docs/sandbox.md),
// or to one whose owner explicitly accepted the risk with
// --unsafe-no-sandbox. Runners report which when they register; runners that
// registered before they reported it count as having none.

import (
	"context"
	"database/sql"
	"strings"

	"jove.run/jove/internal/api"
)

// runnerSandbox is what a registering runner says about its sandbox.
type runnerSandbox struct {
	mode   string // api.SandboxNone, api.SandboxSeatbelt or api.SandboxBubblewrap
	unsafe bool   // takes public groups' tasks without a sandbox
}

// sandboxFrom validates what a registering runner reports.
func sandboxFrom(req api.RegisterRunnerRequest) (runnerSandbox, error) {
	mode := strings.TrimSpace(req.Sandbox)
	switch mode {
	case "":
		mode = api.SandboxNone // an older runner, which never sandboxes
	case api.SandboxNone, api.SandboxSeatbelt, api.SandboxBubblewrap:
	default:
		return runnerSandbox{}, errorf(ErrInvalid, "unknown sandbox %q: expected %s, %s or %s",
			req.Sandbox, api.SandboxNone, api.SandboxSeatbelt, api.SandboxBubblewrap)
	}
	// The flag only means something without a sandbox; recording it for a
	// sandboxed runner would make it look riskier than it is.
	return runnerSandbox{mode: mode, unsafe: req.UnsafeNoSandbox && mode == api.SandboxNone}, nil
}

func saveSandbox(ctx context.Context, tx *sql.Tx, runnerID int64, sb runnerSandbox) error {
	_, err := tx.ExecContext(ctx, `UPDATE runners SET sandbox = ?, unsafe_no_sandbox = ? WHERE id = ?`, sb.mode, sb.unsafe, runnerID)
	return err
}

// sandboxGate is pickTask's condition on runner r and project p: a project
// in a public group needs a runner with a sandbox, or one started with
// --unsafe-no-sandbox. Personal projects belong to no group.
const sandboxGate = `(r.sandbox <> 'none' OR r.unsafe_no_sandbox
       OR NOT EXISTS (SELECT 1 FROM groups g WHERE g.owner_id = p.owner_id AND g.visibility = 'public'))`

// projectIsPublic reports whether a project belongs to a public group.
func projectIsPublic(ctx context.Context, q querier, projectID int64) (bool, error) {
	var public bool
	err := q.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM projects p JOIN groups g ON g.owner_id = p.owner_id
		               WHERE p.id = ? AND g.visibility = 'public')`, projectID).Scan(&public)
	return public, err
}
