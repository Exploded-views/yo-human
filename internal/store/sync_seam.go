package store

import (
	"os"
	"testing"
)

// syncFile is the one place the store flushes a file or directory to disk. It is a package variable
// so other packages' tests can skip the flush; production always uses the real Sync.
var syncFile = func(f *os.File) error { return f.Sync() }

// SkipSyncForTests makes the store skip its fsync calls and returns a func that restores the
// previous behaviour. It exists only for other packages' tests, which do not test durability, and
// it panics outside a test binary.
func SkipSyncForTests() (restore func()) {
	if !testing.Testing() {
		panic("store.SkipSyncForTests called outside a test binary")
	}
	prev := syncFile
	syncFile = func(*os.File) error { return nil }
	return func() { syncFile = prev }
}
