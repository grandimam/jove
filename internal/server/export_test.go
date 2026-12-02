package server

import (
	"context"
	"time"
)

// SetPublishBackoff shortens the wait between tries at opening a pull
// request, for tests. Call it before Run.
func SetPublishBackoff(s *Server, d time.Duration) { s.publishBackoff = d }

// SetInlineBudget changes how much goes inline in create-tree requests: at
// most file bytes of one file, and tree bytes in one request. Call it
// before Run.
func SetInlineBudget(s *Server, file, tree int) { s.inline = inlineBudget{file, tree} }

// The inline budget a server starts with.
var MaxInlineFile, MaxInlineTree = defaultInline.file, defaultInline.tree

// PollPRs asks GitHub about every pull request jove follows, once, as the
// background loop does every Config.PRPoll.
func PollPRs(s *Server, ctx context.Context) { s.pollPRs(ctx) }
