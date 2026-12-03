package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyTreePreservesDirectoryModes(t *testing.T) {
	src := t.TempDir()
	sub := filepath.Join(src, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(src, 0o755) })

	dst := filepath.Join(t.TempDir(), "dst")
	if err := CopyTree(New(), src, dst); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dst, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("subdir mode=%o want 700", fi.Mode().Perm())
	}
	rootFi, _ := os.Stat(dst)
	if rootFi.Mode().Perm() != 0o500 {
		t.Fatalf("root mode=%o want 500", rootFi.Mode().Perm())
	}
	// And the fingerprints match across the copy.
	a, _ := HashTree(New(), src)
	b, _ := HashTree(New(), dst)
	if a != b {
		t.Fatalf("fingerprint differs after copy:\n%s\n%s", a, b)
	}
	_ = os.Chmod(dst, 0o755) // allow cleanup
	_ = os.Chmod(filepath.Join(dst, "sub"), 0o755)
}

func TestWriteFileAtomicSyncsDir(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.json")
	if err := WriteFileAtomic(p, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(p); string(data) != "hi" {
		t.Fatalf("content %q", data)
	}
}

func TestHashTreeDoesNotSilentlySkipDeepFiles(t *testing.T) {
	root := t.TempDir()
	dir := root
	for i := 0; i < 40; i++ {
		dir = filepath.Join(dir, "d")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	payload := filepath.Join(dir, "payload")
	if err := os.WriteFile(payload, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := HashTree(New(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payload, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := HashTree(New(), root)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatalf("HashTree ignored a content change deeper than 32 levels")
	}
}
