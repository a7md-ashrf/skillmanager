// Package fsx is the only place skillmanager touches the filesystem. Everything
// else takes an FS so behaviour can be tested on a temp directory.
package fsx

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FS is the subset of the filesystem skillmanager needs.
type FS interface {
	ReadFile(string) ([]byte, error)
	ReadDir(string) ([]os.DirEntry, error)
	Stat(string) (os.FileInfo, error)
	Lstat(string) (os.FileInfo, error)
	MkdirAll(string, os.FileMode) error
	Rename(string, string) error
	RemoveAll(string) error
	Readlink(string) (string, error)
	Symlink(string, string) error
	// Writable reports whether the current process can write to p
	// (and, for a directory, create/remove entries inside it).
	Writable(string) bool
	// WriteFileAtomic writes data to path atomically (temp file in the
	// same directory + rename). It honours the FS seam like every other call.
	WriteFileAtomic(string, []byte, os.FileMode) error
}

// OS is the real filesystem.
type OS struct{}

// New returns an FS backed by the operating system.
func New() OS { return OS{} }

func (OS) ReadFile(p string) ([]byte, error)       { return os.ReadFile(p) }
func (OS) ReadDir(p string) ([]os.DirEntry, error) { return os.ReadDir(p) }
func (OS) Stat(p string) (os.FileInfo, error)      { return os.Stat(p) }
func (OS) Lstat(p string) (os.FileInfo, error)     { return os.Lstat(p) }
func (OS) MkdirAll(p string, m os.FileMode) error  { return os.MkdirAll(p, m) }
func (OS) Rename(a, b string) error                { return os.Rename(a, b) }
func (OS) RemoveAll(p string) error                { return os.RemoveAll(p) }
func (OS) Readlink(p string) (string, error)       { return os.Readlink(p) }
func (OS) Symlink(oldname, newname string) error   { return os.Symlink(oldname, newname) }
func (OS) Chmod(p string, mode os.FileMode) error  { return os.Chmod(p, mode) }

// Writable reports whether the current process has write access to p.
// Unlike checking mode bits, this reflects the effective uid/gid and ACLs,
// and works for directories (not just owner-write permission).
func (OS) Writable(p string) bool { return writable(p) }

// WriteFileAtomic writes data atomically through the FS seam.
func (OS) WriteFileAtomic(p string, data []byte, mode os.FileMode) error {
	return WriteFileAtomic(p, data, mode)
}

// Exists reports whether p exists.
func Exists(f FS, p string) bool {
	_, err := f.Lstat(p)
	return err == nil
}

// IsDir reports whether p is a directory (following symlinks).
func IsDir(f FS, p string) bool {
	fi, err := f.Stat(p)
	return err == nil && fi.IsDir()
}

// WriteFileAtomic writes data to path via a temp file in the same directory,
// so a crash never leaves a half-written file behind.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	tmpName = ""
	// fsync the containing directory so the rename itself survives power loss.
	syncDir(dir)
	return nil
}

// syncDir best-effort fsyncs a directory. It is a no-op where the platform
// cannot open directories for syncing.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// TreeSize counts files and bytes below root without following symlinks.
func TreeSize(f FS, root string) (files int, bytes int64, err error) {
	fi, err := f.Lstat(root)
	if err != nil {
		return 0, 0, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return 0, 0, nil
	}
	if !fi.IsDir() {
		return 1, fi.Size(), nil
	}
	entries, err := f.ReadDir(root)
	if err != nil {
		return files, bytes, nil
	}
	for _, e := range entries {
		child := filepath.Join(root, e.Name())
		cfi, err := f.Lstat(child)
		if err != nil {
			continue
		}
		switch {
		case cfi.Mode()&os.ModeSymlink != 0:
			files++
		case cfi.IsDir():
			cf, cb, _ := TreeSize(f, child)
			files += cf
			bytes += cb
		default:
			files++
			bytes += cfi.Size()
		}
	}
	return files, bytes, nil
}

// HashTree fingerprints a directory tree (paths, modes, contents, link targets)
// so a move can be verified byte-for-byte.
func HashTree(f FS, root string) (string, error) {
	h := sha256.New()
	paths, err := listTree(f, root)
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	base := root
	for _, rel := range paths {
		abs := filepath.Join(base, rel)
		fi, err := f.Lstat(abs)
		if err != nil {
			return "", err
		}
		// Hash mode type AND permission bits: a 0644 -> 0777 change must move
		// the fingerprint, and it must match after a copy.
		fmt.Fprintf(h, "%s\x00%s\x00%o\x00", rel, fi.Mode().Type().String(), fi.Mode().Perm())
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			target, err := f.Readlink(abs)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "%s\x00", target)
		case fi.IsDir():
		default:
			data, err := f.ReadFile(abs)
			if err != nil {
				return "", err
			}
			sum := sha256.Sum256(data)
			fmt.Fprintf(h, "%x\x00", sum)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// listTree returns every path below root as a slash-separated relative path.
func listTree(f FS, root string) ([]string, error) {
	fi, err := f.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return []string{"."}, nil
	}
	var out []string
	if !fi.IsDir() { // already returned above; safety
		return []string{"."}, nil
	}
	out = append(out, ".") // the root itself, so its permissions are hashed
	var walk func(dir, prefix string, depth int) error
	walk = func(dir, prefix string, depth int) error {
		if depth > 32 {
			return nil
		}
		entries, err := f.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			rel := e.Name()
			if prefix != "" {
				rel = prefix + "/" + e.Name()
			}
			out = append(out, rel)
			cfi, err := f.Lstat(filepath.Join(dir, e.Name()))
			if err != nil || cfi.Mode()&os.ModeSymlink != 0 || !cfi.IsDir() {
				continue
			}
			if err := walk(filepath.Join(dir, e.Name()), rel, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

// CopyTree duplicates src into dst, preserving modes and symlinks.
func CopyTree(f FS, src, dst string) error {
	fi, err := f.Lstat(src)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := f.Readlink(src)
		if err != nil {
			return err
		}
		return f.Symlink(target, dst)
	}
	if !fi.IsDir() {
		data, err := f.ReadFile(src)
		if err != nil {
			return err
		}
		// Write through the FS seam, not the real OS, so CopyTree is testable.
		return f.WriteFileAtomic(dst, data, fi.Mode().Perm())
	}
	// Create the directory writable, populate it, then apply its real mode
	// afterwards (a read-only mode must not block child creation).
	if err := f.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := f.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := CopyTree(f, filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	// Apply the directory's own mode after children are copied: MkdirAll is
	// filtered by umask, and children may have tightened it. A read-only
	// source directory must round-trip as read-only.
	if err := chmod(f, dst, fi.Mode().Perm()); err != nil {
		return err
	}
	return nil
}

// chmod applies mode to p through the FS seam when supported.
func chmod(f FS, p string, mode os.FileMode) error {
	if c, ok := f.(interface {
		Chmod(string, os.FileMode) error
	}); ok {
		return c.Chmod(p, mode)
	}
	return os.Chmod(p, mode)
}

// Move relocates src to dst, preferring an atomic rename and falling back to a
// verified copy when the two paths live on different devices. It reports which
// strategy was used: "rename" or "copy".
func Move(f FS, src, dst string) (string, error) {
	if Exists(f, dst) {
		return "", fmt.Errorf("%s already exists", dst)
	}
	if err := f.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := f.Rename(src, dst); err == nil {
		return "rename", nil
	} else if !isCrossDevice(err) {
		// Only fall back to copy for cross-device moves. A permission
		// error (or anything else) must not trigger a copy + remove-source,
		// which could partially remove `src`.
		return "", err
	}
	if err := CopyTree(f, src, dst); err != nil {
		_ = f.RemoveAll(dst)
		return "", fmt.Errorf("copy %s -> %s: %w", src, dst, err)
	}
	want, err := HashTree(f, src)
	if err != nil {
		_ = f.RemoveAll(dst)
		return "", err
	}
	got, err := HashTree(f, dst)
	if err != nil {
		_ = f.RemoveAll(dst)
		return "", err
	}
	if want != got {
		_ = f.RemoveAll(dst)
		return "", fmt.Errorf("copy verification failed for %s", src)
	}
	if err := f.RemoveAll(src); err != nil {
		// `dst` holds a verified full copy; do NOT remove it. `src` may be
		// partially removed, but nothing is lost. Caller can recover.
		return "", err
	}
	return "copy", nil
}

// isCrossDevice reports whether err is a cross-device (different filesystem)
// rename error. The exact errno differs per platform.
func isCrossDevice(err error) bool { return crossDevice(err) }

// SafeSegment turns an arbitrary path fragment into a single path segment.
func SafeSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "_"
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

// ShortHash is a stable, readable fingerprint used for journal ids.
func ShortHash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])[:12]
}

var _ io.Reader = (*os.File)(nil)
