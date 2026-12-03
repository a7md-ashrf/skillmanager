//go:build !windows

package fsx

import (
	"errors"
	"syscall"
)

// crossDevice reports whether err is an EXDEV (different filesystem) error.
func crossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }
