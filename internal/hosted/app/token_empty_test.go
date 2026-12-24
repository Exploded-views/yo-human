package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A flag that is given but empty (a script's unset variable) is refused, so that it never gives
// more than was asked: a crew token for a session token, or the default database for a named one.

// wantEmptyRefused fails unless the command is a usage error that mints no token and stores no row.
// It returns stderr.
func (a adminEnv) wantEmptyRefused(args ...string) string {
	a.t.Helper()
	code, out, errs := a.run(args...)
	if code != ExitUsage || out != "" || tokenRE.MatchString(errs) {
		a.t.Fatalf("%q: code=%d stdout=%d bytes, token on stderr=%v, want usage error 64 and no token",
			args, code, len(out), tokenRE.MatchString(errs))
	}
	if rows := a.listRows(); len(rows) != 0 {
		a.t.Fatalf("%q: %d token rows stored, want none", args, len(rows))
	}
	return errs
}

func TestTokenCreateEmptySessionMintsNothing(t *testing.T) {
	for _, session := range [][]string{{"--session", ""}, {"--session="}} {
		a := registered(t, "s1")
		args := append([]string{"token", "create", "--name", "n1", "--swarm", "c1"}, session...)
		errs := a.wantEmptyRefused(args...)
		if !strings.Contains(errs, "--session") || !strings.Contains(errs, "empty") {
			t.Errorf("%q: stderr %q, want it to say --session is empty", args, errs)
		}
	}
}

func TestTokenCreateEmptySwarmWithSessionIsRefused(t *testing.T) {
	registered(t, "s1").wantEmptyRefused("token", "create", "--session", "s1", "--swarm", "")
}

func TestTokenCreateEmptyNameWithSessionIsRefused(t *testing.T) {
	registered(t, "s1").wantEmptyRefused("token", "create", "--session", "s1", "--name", "")
}

// databaseCommands is each admin command that takes --db, with otherwise valid flags.
var databaseCommands = [][]string{
	{"token", "create", "--name", "n1", "--swarm", "c1"},
	{"token", "create-desk-starter", "--name", "mac"},
	{"token", "create-duet", "--name", "portal"},
	{"token", "list"},
	{"token", "revoke", "--name", "n1"},
	{"token", "rotate", "--session", "s1"},
	{"registry", "set", "--crew", "c1", "--session", "s1", "--prefix", "ps1", "--role", "member"},
	{"registry", "list"},
	{"check"},
	{"outbox", "test"},
}

func TestAnEmptyDatabasePathIsRefused(t *testing.T) {
	for _, cmd := range databaseCommands {
		t.Run(strings.Join(cmd[:min(2, len(cmd))], " "), func(t *testing.T) {
			a := newAdmin(t)
			args := append(append([]string{}, cmd...), "--db", "")
			code, out, errs := a.run(args...)
			if code != ExitUsage || out != "" || !strings.Contains(errs, "--db") {
				t.Errorf("%q: code=%d stdout=%d bytes err=%q, want usage error 64 naming --db", args, code, len(out), errs)
			}
			if _, err := os.Stat(a.path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%q: stat of the environment's database: %v, want no file", args, err)
			}
		})
	}
}

// TestEveryDatabaseCommandIsInTheTable counts the calls of a.flags() in this package's code, one
// per command that takes --db.
func TestEveryDatabaseCommandIsInTheTable(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Clean(f))
		if err != nil {
			t.Fatal(err)
		}
		calls += strings.Count(string(src), "a.flags()")
	}
	if calls != len(databaseCommands) {
		t.Errorf("%d calls of a.flags(), %d commands in databaseCommands: a new command that takes --db goes in that table",
			calls, len(databaseCommands))
	}
}
