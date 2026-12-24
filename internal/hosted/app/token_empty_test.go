package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// withThreeTokens is a database with a live node, desk starter and Duet portal token.
func withThreeTokens(t *testing.T) adminEnv {
	t.Helper()
	a := newAdmin(t)
	a.create("token", "create", "--name", "n1", "--swarm", "c1")
	a.create("token", "create-desk-starter", "--name", "mac")
	a.create("token", "create-duet", "--name", "portal")
	return a
}

// liveNames is the names of the tokens that are not revoked.
func (a adminEnv) liveNames() []string {
	a.t.Helper()
	var names []string
	for _, r := range a.listRows() {
		if r[7] == "-" {
			names = append(names, r[0])
		}
	}
	slices.Sort(names)
	return names
}

func TestTokenRevokeEmptyNameRevokesNothing(t *testing.T) {
	all := []string{"mac", "n1", "portal"}
	for _, flags := range [][]string{{"--name", "", "--desk-all"}, {"--name=", "--duet-all"}, {"--name", ""}} {
		a := withThreeTokens(t)
		args := append([]string{"token", "revoke"}, flags...)
		code, out, errs := a.run(args...)
		if code != ExitUsage || out != "" || !strings.Contains(errs, "--name") || !strings.Contains(errs, "empty") {
			t.Errorf("%q: code=%d stdout=%d bytes err=%q, want usage error 64 saying --name is empty", args, code, len(out), errs)
		}
		if live := a.liveNames(); !slices.Equal(live, all) {
			t.Errorf("%q: live tokens %q, want all of %q", args, live, all)
		}
	}
	a := withThreeTokens(t)
	if code, _, errs := a.run("token", "revoke", "--desk-all"); code != ExitOK {
		t.Fatalf("revoke --desk-all: code=%d err=%q", code, errs)
	}
	if live := a.liveNames(); !slices.Equal(live, []string{"n1", "portal"}) {
		t.Errorf("after revoke --desk-all: live tokens %q, want n1 and portal", live)
	}
}

// listings is everything the two list commands show.
func (a adminEnv) listings() string {
	a.t.Helper()
	var all string
	for _, noun := range []string{"token", "registry"} {
		code, out, errs := a.run(noun, "list")
		if code != ExitOK {
			a.t.Fatalf("%s list: code=%d err=%q", noun, code, errs)
		}
		all += out
	}
	return all
}

func TestEveryTakingCommandRefusesAnEmptyName(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--session", "s1")
	a.create("token", "create-duet", "--name", "portal")
	before := a.listings()
	set := func(crew, session, prefix, role string) []string {
		return []string{"registry", "set", "--crew", crew, "--session", session, "--prefix", prefix, "--role", role}
	}
	for _, args := range [][]string{
		{"token", "rotate", "--session", ""},
		{"token", "create-duet", "--name", "", "--replace"},
		set("", "s1", "ps1", "lead"),
		set("c1", "", "ps1", "lead"),
		set("c1", "s1", "", "lead"),
		set("c1", "s1", "ps1", ""),
	} {
		code, out, errs := a.run(args...)
		if code != ExitUsage || out != "" || tokenRE.MatchString(errs) {
			t.Errorf("%q: code=%d stdout=%d bytes, want usage error 64 and no output", args, code, len(out))
		}
		if after := a.listings(); after != before {
			t.Errorf("%q: the listings changed from %q to %q", args, before, after)
		}
	}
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
