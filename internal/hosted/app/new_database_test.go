package app

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// The new-database line is for a database that held nothing: an empty file left by a start that
// broke off counts, an older database that is upgraded does not.

// emptyDatabaseFile makes path a zero-byte 0600 file in a 0700 folder.
func emptyDatabaseFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestACreatingCommandSaysItMadeADatabaseOfAnEmptyFile(t *testing.T) {
	a := newAdmin(t)
	emptyDatabaseFile(t, a.path)
	code, _, errs := a.run("registry", "set", "--crew", "c1", "--session", "s1", "--prefix", "ps1", "--role", "member")
	if code != ExitOK || errs != newDatabaseLine("registry set")+"\n" {
		t.Errorf("on an empty file: exit %d, stderr %q, want exit 0 and the one line", code, errs)
	}
	if code, _, errs := a.set("s1", "c1", "ps1", "lead"); code != ExitOK || errs != "" {
		t.Errorf("on the file it made: exit %d, stderr %q, want exit 0 and nothing", code, errs)
	}
}

func TestServeSaysItMadeADatabaseOfAnEmptyFile(t *testing.T) {
	replaceServe(t, nil)
	m := serveEnv(t)
	emptyDatabaseFile(t, m["YH_DB_PATH"])
	for start, want := range []int{1, 0} {
		var out, errs bytes.Buffer
		if code := Run([]string{"serve"}, Env(lookupOf(m)), &out, &errs); code != ExitOK {
			t.Fatalf("start %d: exit %d, stderr %q", start+1, code, errs.String())
		}
		if n := timesSaid(errs.String(), newDatabaseLine("serve")); n != want {
			t.Errorf("start %d: stderr %q says it made a database %d times, want %d", start+1, errs.String(), n, want)
		}
	}
}

// olderDatabase makes path a database one schema version behind, by running every migration but
// the last.
func olderDatabase(t *testing.T, path string) {
	t.Helper()
	files, err := filepath.Glob("../db/migrations/*.sql")
	if err != nil || len(files) < 2 {
		t.Fatalf("migrations: %d files, err %v", len(files), err)
	}
	emptyDatabaseFile(t, path)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	older := files[:len(files)-1]
	for _, f := range older {
		body, err := os.ReadFile(filepath.Clean(f))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if _, err := raw.Exec(fmt.Sprintf("PRAGMA user_version = %d", len(older))); err != nil {
		t.Fatal(err)
	}
}

func TestAnUpgradedDatabaseIsNotCalledNew(t *testing.T) {
	a := newAdmin(t)
	olderDatabase(t, a.path)
	if code, _, errs := a.set("s1", "c1", "ps1", "member"); code != ExitOK || errs != "" {
		t.Errorf("on an older database: exit %d, stderr %q, want exit 0 and nothing", code, errs)
	}
}
