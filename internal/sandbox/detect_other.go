//go:build !darwin && !linux

package sandbox

import (
	"fmt"
	"runtime"
)

var platformHiddenPaths []string

func detect() (Sandbox, error) {
	return nil, fmt.Errorf("%w: jove has no sandbox for %s yet", ErrUnavailable, runtime.GOOS)
}
