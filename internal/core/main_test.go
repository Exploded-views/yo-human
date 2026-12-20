package core

import (
	"os"
	"testing"

	"github.com/Exploded-views/yo-human/internal/store"
)

// TestMain skips the store's fsync for this package's tests, which do not test durability.
func TestMain(m *testing.M) {
	restore := store.SkipSyncForTests()
	code := m.Run()
	restore()
	os.Exit(code)
}
