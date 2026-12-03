// Package lockfile provides a small cross-process advisory lock built on a
// separate lock file (never the protected file itself, which atomic rename
// would replace). Platform specifics live in lock_unix.go / lock_windows.go.
package lockfile

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DefaultTimeout is how long Lock waits for a contended lock before failing.
const DefaultTimeout = 10 * time.Second

// Lock acquires an exclusive advisory lock on the lock file at path, creating
// it (and its parent directory) if needed. It blocks up to timeout; on timeout
// it returns an error and acquires nothing. The returned unlock releases the
// lock and closes the file; it is safe to call once.
func Lock(path string, timeout time.Duration) (unlock func() error, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	deadline := time.Now().Add(timeout)
	// Fast path, then retry briefly: another process may hold it for a moment.
	for {
		err := lockFile(f)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("could not acquire lock %s within %s: %w", path, timeout, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	done := false
	return func() error {
		if done {
			return nil
		}
		done = true
		err := unlockFile(f)
		cerr := f.Close()
		if err != nil {
			return err
		}
		return cerr
	}, nil
}
