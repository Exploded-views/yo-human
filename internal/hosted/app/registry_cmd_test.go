package app

import (
	"strings"
	"testing"
)

// runShort is run with stderr cut to its first line, so a failure prints a line, not the usage text.
func (a adminEnv) runShort(args ...string) (int, string, string) {
	a.t.Helper()
	code, out, errs := a.run(args...)
	first, _, _ := strings.Cut(errs, "\n")
	return code, out, first
}

func (a adminEnv) set(session, crew, prefix, role string) (int, string, string) {
	a.t.Helper()
	return a.runShort("registry", "set", "--crew", crew, "--session", session, "--prefix", prefix, "--role", role)
}

func TestRegistrySetAndList(t *testing.T) {
	a := newAdmin(t)
	for _, r := range [][4]string{{"b", "crew", "bb", "member"}, {"a", "crew", "aa", "lead"}} {
		if code, out, errs := a.run("registry", "set", "--crew", r[1], "--session", r[0], "--prefix", r[2], "--role", r[3]); code != ExitOK || out != "" || !onlyNewDatabase(errs, "registry set") {
			t.Fatalf("set %v: code=%d out=%q err=%q", r, code, out, errs)
		}
	}
	code, out, errs := a.runShort("registry", "list")
	want := "SESSION\tCREW\tPREFIX\tROLE\na\tcrew\taa\tlead\nb\tcrew\tbb\tmember\n"
	if code != ExitOK || errs != "" || out != want {
		t.Fatalf("list: code=%d out=%q err=%q, want %q", code, out, errs, want)
	}
	if code, _, _ := a.set("a", "crew", "aa", "member"); code != ExitOK { // a role change
		t.Errorf("changing a role: code=%d", code)
	}
}

func TestRegistrySetRefusals(t *testing.T) {
	a := newAdmin(t)
	a.set("a", "crew", "aa", "lead")
	for _, c := range []struct {
		name, session, crew, prefix, role string
		code                              int
		say                               string
	}{
		{"a prefix owned by another session", "b", "crew", "aa", "member", ExitFailed, "prefix"},
		{"a session in another crew", "a", "other", "aa", "lead", ExitFailed, "already registered"},
		{"a session with another prefix", "a", "crew", "az", "lead", ExitFailed, "already registered"},
		{"a bad session", "A B", "crew", "bb", "member", ExitUsage, "--session"},
		{"a bad crew", "b", "human", "bb", "member", ExitUsage, "--crew"},
		{"a bad prefix", "b", "crew", "B-", "member", ExitUsage, "--prefix"},
		{"a bad role", "b", "crew", "bb", "boss", ExitUsage, "--role"},
		{"a reserved session name", "watcher", "crew", "bb", "member", ExitUsage, "--session"},
		{"another reserved session name", "human", "crew", "bb", "member", ExitUsage, "--session"},
		{"a reserved prefix", "b", "crew", "w", "member", ExitUsage, "--prefix"},
	} {
		code, out, errs := a.set(c.session, c.crew, c.prefix, c.role)
		if code != c.code || out != "" || !strings.Contains(errs, c.say) {
			t.Errorf("%s: code=%d out=%q err=%q", c.name, code, out, errs)
		}
	}
}

func TestRegistryUsage(t *testing.T) {
	a := newAdmin(t)
	for _, args := range [][]string{{"registry"}, {"registry", "bogus"}, {"registry", "set"}, {"registry", "set", "--bogus"}, {"registry", "list", "--bogus"}, {"registry", "list", "extra"}} {
		if code, out, _ := a.run(args...); code != ExitUsage || out != "" {
			t.Errorf("%v: code=%d out=%q", args, code, out)
		}
	}
	if code, _, _ := a.run("registry", "set", "-h"); code != ExitOK {
		t.Errorf("-h: code=%d", code)
	}
}

func TestRegistryListNeedsADatabaseAndSetFailsOnABrokenOne(t *testing.T) {
	a := newAdmin(t)
	if code, out, errs := a.runShort("registry", "list"); code != ExitFailed || out != "" || errs == "" {
		t.Errorf("list with no database: code=%d out=%q err=%q", code, out, errs)
	}
	a.set("a", "crew", "aa", "lead")
	a.breakTable("crew_registry")
	for _, args := range [][]string{{"registry", "list"}, {"registry", "set", "--crew", "crew", "--session", "b", "--prefix", "bb", "--role", "member"}} {
		if code, out, errs := a.runShort(args...); code != ExitStore || out != "" || !strings.Contains(errs, "no such table") {
			t.Errorf("%v: code=%d out=%q err=%q", args, code, out, errs)
		}
	}
}

func TestRegistryUsageLineListsTheCommand(t *testing.T) {
	a := newAdmin(t)
	_, _, errs := a.run()
	if !strings.Contains(errs, "registry") {
		t.Error("the usage text does not list the registry command")
	}
}
