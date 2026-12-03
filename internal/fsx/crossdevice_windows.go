//go:build windows

package fsx

import (
	"errors"

	"golang.org/x/sys/windows"
)

// crossDevice reports whether err is a cross-volume rename error on Windows.
func crossDevice(err error) bool { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }
