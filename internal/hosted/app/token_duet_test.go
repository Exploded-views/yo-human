package app

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

var duetPrincipal = bus.Principal{Kind: bus.PrincipalDuet, Name: "duet"}

func TestCreateDuetPrintsExactlyOneToken(t *testing.T) {
	a := newAdmin(t)
	code, out, errs := a.run("token", "create-duet", "--name", "portal")
	if code != ExitOK || !onlyNewDatabase(errs, "token create-duet") {
		t.Fatalf("code=%d err=%q", code, errs)
	}
	if strings.Count(out, "\n") != 1 || !regexp.MustCompile(`^yhq_[a-z2-7]{52}\n$`).MatchString(out) || len(out) != 57 {
		t.Fatalf("stdout is not exactly one yhq_ token line (%d bytes)", len(out))
	}
}

func TestDuetPortalTokenVerifiesAsDuetOnly(t *testing.T) {
	a := newAdmin(t)
	node := a.create("token", "create", "--name", "ci-1", "--swarm", "crew")
	duet := a.create("token", "create-duet", "--name", "portal")
	if p, err := a.verify(duet); err != nil || p != duetPrincipal {
		t.Fatalf("the portal token verified as %+v, err=%v, want Duet", p, err)
	}
	if p, err := a.verify(node); err != nil || p == duetPrincipal || p.Kind != bus.PrincipalNode {
		t.Fatalf("a node token verified as %+v, err=%v", p, err)
	}
	// Neither token passes for the other's kind by swapping the prefix.
	if _, err := a.verify(auth.PrefixNode + duet[4:]); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("the portal body under yhn_: err=%v", err)
	}
	if _, err := a.verify(auth.PrefixDuetPortal + node[4:]); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("a node body under yhq_: err=%v", err)
	}
}

func TestCreateDuetRefusedWhileOneIsLive(t *testing.T) {
	a := newAdmin(t)
	first := a.create("token", "create-duet", "--name", "portal")
	code, out, errs := a.run("token", "create-duet", "--name", "portal-2")
	if code != ExitFailed || out != "" || !strings.Contains(errs, "--replace") {
		t.Fatalf("code=%d out=%q err=%q, want a refusal that names --replace", code, out, errs)
	}
	if tokenRE.MatchString(errs) || strings.Contains(errs, first) {
		t.Fatal("the refusal holds a token")
	}
	if _, err := a.verify(first); err != nil {
		t.Fatalf("a refused create revoked the live token: %v", err)
	}
	_, list, _ := a.run("token", "list")
	if strings.Contains(list, "portal-2") {
		t.Fatal("the refused token was stored")
	}
}

func TestCreateDuetReplaceRevokesTheOld(t *testing.T) {
	a := newAdmin(t)
	first := a.create("token", "create-duet", "--name", "portal")
	second := a.create("token", "create-duet", "--name", "portal", "--replace")
	if first == second {
		t.Fatal("two mints gave the same token")
	}
	if _, err := a.verify(first); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("the replaced token: err=%v, want ErrInvalid", err)
	}
	if p, err := a.verify(second); err != nil || p != duetPrincipal {
		t.Fatalf("the new token: p=%+v err=%v", p, err)
	}
	// Only the new one is live.
	if code, _, _ := a.run("token", "create-duet", "--name", "third"); code != ExitFailed {
		t.Fatalf("a third create without --replace: code=%d, want %d", code, ExitFailed)
	}
}

func TestCreateDuetReplaceWithNothingLive(t *testing.T) {
	a := newAdmin(t)
	tok := a.create("token", "create-duet", "--name", "portal", "--replace")
	if p, err := a.verify(tok); err != nil || p != duetPrincipal {
		t.Fatalf("p=%+v err=%v", p, err)
	}
}

func TestDuetAllRevokesThePortalToken(t *testing.T) {
	a := newAdmin(t)
	node := a.create("token", "create", "--name", "ci-1", "--swarm", "crew")
	duet := a.create("token", "create-duet", "--name", "portal")
	if code, out, errs := a.run("token", "revoke", "--duet-all"); code != ExitOK || out != "" || errs != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if _, err := a.verify(duet); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("after --duet-all: err=%v, want ErrInvalid", err)
	}
	if _, err := a.verify(node); err != nil {
		t.Fatalf("--duet-all revoked a node: %v", err)
	}
	// With the slot free, a new portal token can be minted without --replace.
	a.create("token", "create-duet", "--name", "portal")
}

func TestRevokeByNameRevokesThePortalToken(t *testing.T) {
	a := newAdmin(t)
	duet := a.create("token", "create-duet", "--name", "portal")
	if code, out, errs := a.run("token", "revoke", "--name", "portal"); code != ExitOK || out != "" || errs != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	if _, err := a.verify(duet); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("after revoke --name: err=%v, want ErrInvalid", err)
	}
}

// portalRow runs `token list` and returns its one data row's columns and the whole output.
func (a adminEnv) portalRow() (cols []string, list string) {
	a.t.Helper()
	code, list, errs := a.run("token", "list")
	lines := strings.Split(strings.TrimSuffix(list, "\n"), "\n")
	if code != ExitOK || errs != "" || len(lines) != 2 {
		a.t.Fatalf("code=%d err=%q list=%q", code, errs, list)
	}
	cols = strings.Split(lines[1], "\t")
	if len(cols) != 8 {
		a.t.Fatalf("token list row has %d columns, want 8: %q", len(cols), cols)
	}
	return cols, list
}

func TestTokenListShowsThePortalTokenAsDuetPortal(t *testing.T) {
	a := newAdmin(t)
	duet := a.create("token", "create-duet", "--name", "portal")
	if _, err := a.verify(duet); err != nil {
		t.Fatal(err)
	}
	cols, list := a.portalRow()
	want := []string{"portal", "duet-portal", "-", "-", duet[:8]}
	if len(cols) != 8 || !slices.Equal(cols[:5], want) || cols[7] != "-" {
		t.Fatalf("row = %q", cols)
	}
	if listHolds(list, duet) {
		t.Fatal("the list holds the token or its hash")
	}
	if !strings.HasPrefix(cols[5], "20") || cols[6] == "-" {
		t.Fatalf("created %q and last used %q: the verify above should have set last used", cols[5], cols[6])
	}
}

// listHolds reports whether text carries more of token than its first 8 characters, or its hash.
func listHolds(text, token string) bool {
	return tokenRE.MatchString(text) || strings.Contains(text, token[:9]) || strings.Contains(text, token[4:]) ||
		strings.Contains(text, auth.Hash(token))
}

func TestTokenListShowsWhenThePortalTokenWasRevoked(t *testing.T) {
	a := newAdmin(t)
	a.create("token", "create-duet", "--name", "portal")
	a.run("token", "revoke", "--name", "portal")
	cols, _ := a.portalRow()
	if _, err := time.Parse(time.RFC3339, cols[7]); err != nil {
		t.Fatalf("a revoked portal token shows revoked %q: %v", cols[7], err)
	}
}

func TestCreateDuetNeverStoresOrLogsTheToken(t *testing.T) {
	a := newAdmin(t)
	var o, e bytes.Buffer
	if code := Run([]string{"token", "create-duet", "--name", "portal"}, a.env, &o, &e); code != ExitOK {
		t.Fatalf("code=%d", code)
	}
	token := strings.TrimSpace(o.String())
	if !onlyNewDatabase(e.String(), "token create-duet") {
		t.Fatalf("stderr holds %d bytes", e.Len())
	}
	for _, f := range []string{a.path, a.path + "-wal"} {
		if b, err := os.ReadFile(f); err == nil && (bytes.Contains(b, []byte(token[4:])) || bytes.Contains(b, []byte(token))) {
			t.Fatalf("%s holds the token", f)
		}
	}
	for _, args := range [][]string{{"token", "create-duet", "--name", "x"}, {"token", "revoke", "--name", "nobody"}, {"token", "create-duet"}} {
		_, out, errs := a.run(args...)
		if strings.Contains(out+errs, token) || tokenRE.MatchString(errs) {
			t.Fatalf("%v: a token in the output", args)
		}
	}
}

func TestCreateDuetNamesValidated(t *testing.T) {
	for _, args := range [][]string{
		{"token", "create-duet"},
		{"token", "create-duet", "--name", "Portal One"},
		{"token", "create-duet", "--name", "portal", "extra"},
		{"token", "create-duet", "--name", "portal", "--swarm", "crew"},
		{"token", "create-duet", "--bogus"},
	} {
		a := newAdmin(t)
		code, out, errs := a.run(args...)
		if code != ExitUsage || out != "" || !strings.Contains(errs, "yo-human-hosted") {
			t.Fatalf("%v: code=%d out=%q err=%q, want 64 and no output", args, code, out, errs)
		}
		if _, err := os.Stat(a.path); err == nil {
			t.Fatalf("%v: a refused command created the database", args)
		}
	}
}

func TestTokenUsageNamesCreateDuet(t *testing.T) {
	a := newAdmin(t)
	if _, _, errs := a.run("token", "bogus"); !strings.Contains(errs, "create-duet") {
		t.Fatalf("usage = %q, want it to name create-duet", errs)
	}
}

func TestCreateDuetNameClashWithLiveNodeIsRefused(t *testing.T) {
	a := newAdmin(t)
	a.create("token", "create", "--name", "portal", "--swarm", "crew")
	code, out, errs := a.run("token", "create-duet", "--name", "portal")
	if code != ExitFailed || out != "" || !strings.Contains(errs, "already") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
}

// TestCreateDuetMintFailureStoresAndPrintsNothing: if minting ever failed, the command fails with
// the store exit code and prints no token.
func TestCreateDuetMintFailureStoresAndPrintsNothing(t *testing.T) {
	old := mintToken
	mintToken = func(string) (string, string, error) { return "", "", errors.New("no entropy") }
	defer func() { mintToken = old }()
	a := newAdmin(t)
	code, out, errs := a.run("token", "create-duet", "--name", "portal")
	if code != ExitStore || out != "" || !strings.Contains(errs, "no entropy") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errs)
	}
	mintToken = old
	_, list, _ := a.run("token", "list")
	if strings.Contains(list, "portal") {
		t.Fatal("a token was stored after a failed mint")
	}
}
