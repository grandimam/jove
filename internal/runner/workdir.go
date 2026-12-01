package runner

import (
	"fmt"
	"os"
	"path/filepath"
)

// DefaultWorkRoot is where runners put their clones: <temp dir>/jove.
func DefaultWorkRoot() string { return filepath.Join(os.TempDir(), "jove") }

// privateDir makes sure root is a directory only you can use, creating it if
// needed. Clones of private repositories go there, and on a shared machine
// someone else could otherwise create it first.
func privateDir(root string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("couldn't create %s for the runner's clones: %w", root, err)
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("couldn't check %s: %w", root, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s should be a directory for the runner's clones, but it's something else. Remove it, or set TMPDIR to another directory", root)
	}
	if !ownedByMe(fi) {
		return fmt.Errorf("%s belongs to another user, so the runner won't put clones there. Set TMPDIR to a directory of your own", root)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(root, 0o700); err != nil {
			return fmt.Errorf("couldn't make %s private: %w", root, err)
		}
	}
	return nil
}
