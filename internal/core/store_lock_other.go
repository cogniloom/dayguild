//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package core

import (
	"fmt"
	"os"
)

func lockStore(path string) (*os.File, error) {
	if path == ":memory:" {
		return nil, nil
	}
	return nil, fmt.Errorf("this platform has no supported tenant store lock; use the Linux Docker image")
}
