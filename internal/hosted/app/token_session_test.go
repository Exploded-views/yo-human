package app

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// A session token is minted for a registered session: the crew comes from the registry, never from
// a flag, and one live token per session is rotated, not stacked.

var oneTokenLine = regexp.MustCompile(`^yhn_[a-z2-7]{52}\n$`)

// registered registers session in crew c1 and returns the environment.
func registered(t *testing.T, sessions ...string) adminEnv {
	t.Helper()
	a := newAdmin(t)
	for _, s := range sessions {
		if code, _, errs := a.set(s, "c1", "p"+s, "member"); code != ExitOK {
			t.Fatalf("registry set %s: code=%d err=%q", s, code, errs)
		}
	}
	return a
}

// listRows runs `token list` and returns the data rows split into columns.
func (a adminEnv) listRows() [][]string {
	a.t.Helper()
	code, out, errs := a.run("token", "list")
	if code != ExitOK || errs != "" {
		a.t.Fatalf("token list: code=%d err=%q", code, errs)
	}
	var rows [][]string
	for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n")[1:] {
		cols := strings.Split(l, "\t")
		if len(cols) != 8 {
			a.t.Fatalf("token list row has %d columns, want 8: %q", len(cols), cols)
		}
		rows = append(rows, cols)
	}
	return rows
}

// wantBound fails unless token verifies to the node principal name, bound to session s1 in crew c1.
func (a adminEnv) wantBound(token, name string) {
	a.t.Helper()
	want := bus.Principal{Kind: bus.PrincipalNode, Name: name, Swarm: "c1", Session: "s1"}
	if p, err := a.verify(token); err != nil || p != want {
		a.t.Fatalf("token verifies to %+v err=%v, want %+v", p, err, want)
	}
}

// wantRefused fails unless the command exits non-zero with no stdout and the fix on stderr.
func (a adminEnv) wantRefused(fix string, args ...string) {
	a.t.Helper()
	code, out, errs := a.run(args...)
	if code == ExitOK || out != "" || tokenRE.MatchString(errs) || !strings.Contains(errs, fix) {
		a.t.Fatalf("%v: code=%d out=%q err=%q, want a refusal naming %q and no token", args, code, out, errs, fix)
	}
}

func TestTokenCreateSession(t *testing.T) {
	a := registered(t, "s1")
	code, out, errs := a.run("token", "create", "--session", "s1")
	if code != ExitOK || errs != "" || !oneTokenLine.MatchString(out) {
		t.Fatalf("code=%d out=%d bytes err=%q, want exactly one token line", code, len(out), errs)
	}
	a.wantBound(strings.TrimSpace(out), "s1")
}

func TestTokenCreateSessionWithName(t *testing.T) {
	a := registered(t, "s1")
	token := a.create("token", "create", "--session", "s1", "--name", "s1-pro")
	a.wantBound(token, "s1-pro")
	rows := a.listRows()
	if len(rows) != 1 || rows[0][0] != "s1-pro" || rows[0][3] != "s1" {
		t.Fatalf("token list rows = %q, want one row named s1-pro for session s1", rows)
	}
}

func TestTokenCreateSessionRefusesSwarmFlag(t *testing.T) {
	a := registered(t, "s1")
	code, out, errs := a.run("token", "create", "--session", "s1", "--swarm", "c1")
	if code != ExitUsage || out != "" || tokenRE.MatchString(errs) {
		t.Fatalf("code=%d out=%q err=%q, want usage error 64 (the swarm comes from the registry)", code, out, errs)
	}
	if !strings.Contains(errs, "--session") || !strings.Contains(errs, "--swarm") {
		t.Fatalf("err=%q, want it to name both --session and --swarm as the conflict", errs)
	}
	if rows := a.listRows(); len(rows) != 0 {
		t.Fatalf("a refused create stored %d rows", len(rows))
	}
}

func TestTokenCreateSessionUnregistered(t *testing.T) {
	a := registered(t, "s1")
	before := a.listRows()
	a.wantRefused("registry set", "token", "create", "--session", "nobody")
	if after := a.listRows(); len(after) != len(before) {
		t.Fatalf("token list changed: %d rows, was %d", len(after), len(before))
	}
}

func TestTokenCreateSessionSecondLive(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--session", "s1")
	a.wantRefused("token rotate --session s1", "token", "create", "--session", "s1")
	if rows := a.listRows(); len(rows) != 1 {
		t.Fatalf("%d rows after a refused second create, want 1", len(rows))
	}
}

// A crew token that holds the name refuses a session token under it, and the fix is another
// --name, not a rotate (there is no session token to rotate).
func TestTokenCreateSessionNameTaken(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--name", "s1", "--swarm", "c1")
	code, out, errs := a.run("token", "create", "--session", "s1")
	if code == ExitOK || out != "" || !strings.Contains(errs, "--name") || strings.Contains(errs, "token rotate") {
		t.Fatalf("code=%d out=%q err=%q, want a refusal that says the name is taken and to pass --name", code, out, errs)
	}
	if rows := a.listRows(); len(rows) != 1 {
		t.Fatalf("%d rows after a refused create, want 1", len(rows))
	}
	a.create("token", "create", "--session", "s1", "--name", "s1-pro")
}

func TestTokenCreateSessionBadFlagsEachNamed(t *testing.T) {
	a := registered(t, "s1")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--session", "s1", "--name", "Bad Name"}, "--name must be"},
		{[]string{"--session", "Bad Session"}, "--session must be"},
	} {
		code, out, errs := a.run(append([]string{"token", "create"}, c.args...)...)
		if code != ExitUsage || out != "" || !strings.Contains(errs, c.want) || strings.Contains(errs, "--swarm") {
			t.Fatalf("%v: code=%d out=%q err=%q, want usage error 64 saying %q and not naming --swarm", c.args, code, out, errs, c.want)
		}
	}
}

// rotateOnce runs `token rotate --session s1`, fails unless it printed exactly one token line,
// and returns that token.
func (a adminEnv) rotateOnce() string {
	a.t.Helper()
	code, out, errs := a.run("token", "rotate", "--session", "s1")
	if code != ExitOK || errs != "" || !oneTokenLine.MatchString(out) {
		a.t.Fatalf("rotate: code=%d out=%d bytes err=%q, want exactly one token line", code, len(out), errs)
	}
	return strings.TrimSpace(out)
}

// wantS1LiveRevoked fails unless the token list shows the given live and revoked rows for s1.
func (a adminEnv) wantS1LiveRevoked(wantLive, wantRevoked int) {
	a.t.Helper()
	live, revoked := 0, 0
	for _, r := range a.listRows() {
		switch {
		case r[3] != "s1":
		case r[7] == "-":
			live++
		default:
			revoked++
		}
	}
	if live != wantLive || revoked != wantRevoked {
		a.t.Fatalf("token list shows %d live and %d revoked rows for s1, want %d and %d", live, revoked, wantLive, wantRevoked)
	}
}

func TestTokenRotate(t *testing.T) {
	a := registered(t, "s1")
	old := a.create("token", "create", "--session", "s1")
	fresh := a.rotateOnce()
	if fresh == old {
		t.Fatal("rotate printed the old token")
	}
	if _, err := a.verify(old); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("the old token verifies with err=%v, want auth.ErrInvalid", err)
	}
	a.wantBound(fresh, "s1")
	a.wantS1LiveRevoked(1, 1)
}

func TestTokenRotateNoLive(t *testing.T) {
	a := registered(t, "s1")
	code, out, errs := a.run("token", "rotate", "--session", "s1")
	if code == ExitOK || code == ExitUsage || out != "" || tokenRE.MatchString(errs) {
		t.Fatalf("code=%d out=%q err=%q, want a non-usage refusal and no token", code, out, errs)
	}
	if !strings.Contains(errs, "no live token") || !strings.Contains(errs, "s1") {
		t.Fatalf("err=%q, want it to say there is no live token for s1", errs)
	}
}

func TestTokenRotateNeedsSession(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--session", "s1")
	code, out, errs := a.run("token", "rotate")
	if code != ExitUsage || out != "" {
		t.Fatalf("code=%d out=%q err=%q, want usage error 64", code, out, errs)
	}
}

func TestTokenRotateBadFlagIsUsage(t *testing.T) {
	a := registered(t, "s1")
	code, out, _ := a.run("token", "rotate", "--bogus")
	if code != ExitUsage || out != "" {
		t.Fatalf("code=%d out=%q, want usage error 64 and nothing on stdout", code, out)
	}
}

func TestTokenRotateStoreFailureExitsStore(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--session", "s1")
	a.breakTable("tokens")
	code, out, errs := a.run("token", "rotate", "--session", "s1")
	if code != ExitStore || out != "" || tokenRE.MatchString(errs) || !strings.Contains(errs, "no such table") {
		t.Fatalf("code=%d out=%q err=%q, want exit store, no token and a no such table error", code, out, errs)
	}
}

func TestTokenCreateSessionStoreFailureExitsStore(t *testing.T) {
	a := registered(t, "s1")
	a.breakTable("tokens")
	code, out, errs := a.run("token", "create", "--session", "s1")
	if code != ExitStore || out != "" || tokenRE.MatchString(errs) || !strings.Contains(errs, "no such table") {
		t.Fatalf("code=%d out=%q err=%q, want exit store, no token and a no such table error", code, out, errs)
	}
}

func TestUsageNamesTokenRotate(t *testing.T) {
	_, _, stderr := runApp(nil)
	_, after, found := strings.Cut(stderr, "\n  token ")
	line, _, _ := strings.Cut(after, "\n")
	if !found || !strings.Contains(line, "rotate") {
		t.Errorf("the usage line of token is %q, want it to name rotate", line)
	}
}

func TestTokenListShowsSession(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--session", "s1")
	a.create("token", "create", "--name", "ci-1", "--swarm", "c1")
	_, out, _ := a.run("token", "list")
	const header = "NAME\tKIND\tSWARM\tSESSION\tPREFIX\tCREATED\tLAST_USED\tREVOKED"
	if first, _, _ := strings.Cut(out, "\n"); first != header {
		t.Fatalf("header = %q, want %q", first, header)
	}
	got := map[string]string{}
	for _, r := range a.listRows() {
		got[r[0]] = r[3]
	}
	if got["s1"] != "s1" || got["ci-1"] != "-" || len(got) != 2 {
		t.Fatalf("session column by name = %v, want s1 for the session token and - for the crew token", got)
	}
}
