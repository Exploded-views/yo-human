package store

import (
	"os"
	"path/filepath"
	"testing"
)

// closedFile returns an *os.File that a real Sync rejects and a no-op accepts.
func closedFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

// countSyncs replaces syncFile with a counting wrapper around the real one and returns the counter.
func countSyncs(t *testing.T) *int {
	t.Helper()
	prev := syncFile
	n := 0
	syncFile = func(f *os.File) error {
		n++
		return prev(f)
	}
	t.Cleanup(func() { syncFile = prev })
	return &n
}

func TestDefaultSyncIsReal(t *testing.T) {
	if err := syncFile(closedFile(t)); err == nil {
		t.Fatal("default syncFile returned nil on a closed file: it is a no-op, not a real Sync")
	}
}

func TestSkipSyncForTestsMakesSyncANoOp(t *testing.T) {
	f := closedFile(t)
	restore := SkipSyncForTests()
	skipped := syncFile(f)
	restore()
	if skipped != nil {
		t.Errorf("syncFile after SkipSyncForTests = %v, want nil", skipped)
	}
	if err := syncFile(f); err == nil {
		t.Error("syncFile after restore returned nil, want the real Sync error")
	}
}

func TestStoreWritesSyncByDefault(t *testing.T) {
	dir := t.TempDir()
	n := countSyncs(t)
	if err := WriteFileAtomic(filepath.Join(dir, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if *n < 2 {
		t.Errorf("WriteFileAtomic synced %d times, want at least 2 (file and directory)", *n)
	}

	*n = 0
	if err := removeSynced(filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if *n < 1 {
		t.Errorf("removeSynced synced %d times, want at least 1 (directory)", *n)
	}
}
