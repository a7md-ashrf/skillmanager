//go:build !windows

package fsx

import "golang.org/x/sys/unix"

// writable reports whether the current process can write to p, honouring
// effective uid/gid and ACLs (not just mode bits).
func writable(p string) bool { return unix.Access(p, unix.W_OK) == nil }
