//go:build !unix

package runner

import "os"

// Elsewhere, the temp dir is already per-user.
func ownedByMe(fi os.FileInfo) bool { return true }
