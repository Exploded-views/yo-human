package db_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// New is true only for the open that made the schema.

// newDBPath is a database path, with no file yet, in a fresh 0700 folder.
func newDBPath(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "bus.db")
}

// openedNew opens path, closes it again, and returns what New said.
func openedNew(t *testing.T, path string) bool {
	t.Helper()
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = d.Close() }()
	return d.New()
}

func TestNewIsTrueOnlyForTheFirstOpen(t *testing.T) {
	path := newDBPath(t)
	if !openedNew(t, path) {
		t.Error("the open of a missing file: New() = false, want true")
	}
	if openedNew(t, path) {
		t.Error("the second open: New() = true, want false")
	}
}

func TestNewIsTrueForAnEmptyFile(t *testing.T) {
	path := newDBPath(t)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !openedNew(t, path) {
		t.Error("the open of a zero-byte file: New() = false, want true")
	}
}

func TestNewIsFalseForAnUpgrade(t *testing.T) {
	if openedNew(t, v8Database(t)) {
		t.Error("the open that upgraded an older schema: New() = true, want false")
	}
}

// walFile makes path a 0600 database file in WAL mode with no table, so user_version is 0.
func walFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	raw := rawOpen(t, path)
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
}

// The file is switched to WAL before the two opens: while a brand-new file is being switched,
// SQLite answers "database is locked" at once, a loud failure that is not this test's matter.
func TestNewIsTrueForOneOfTwoOpensAtOnce(t *testing.T) {
	path := newDBPath(t)
	walFile(t, path)
	start := make(chan struct{})
	var opened [2]*db.DB
	var errs [2]error
	var wg sync.WaitGroup
	for i := range opened {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			opened[i], errs[i] = db.Open(path)
		}()
	}
	close(start)
	wg.Wait()
	made := 0
	for i, d := range opened {
		if errs[i] != nil {
			t.Fatalf("open %d: %v", i, errs[i])
		}
		defer func() { _ = d.Close() }()
		if d.New() {
			made++
		}
	}
	if made != 1 {
		t.Errorf("%d of two opens say New, want 1", made)
	}
}
