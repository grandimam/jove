package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// An agent without a sandbox can write the clone's .git, and `git add`
// runs the post-index-change hook. Collecting the changes must not run it.
func TestCollectingRunsNoHooks(t *testing.T) {
	ws, _ := cloneForTest(t, startFiles)
	marker := filepath.Join(t.TempDir(), "hook-ran")
	for _, name := range []string{"post-index-change", "pre-commit", "post-checkout"} {
		writeFile(t, filepath.Join(ws.dir, ".git", "hooks", name), "#!/bin/sh\necho "+name+" >> "+marker+"\n", true)
	}
	edit(t, ws.dir)
	if _, err := ws.collect(context.Background(), defaultLimits); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("collecting the changes ran hooks the agent left in the clone: %s", b)
	}
}
