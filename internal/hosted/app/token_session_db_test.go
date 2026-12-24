package app

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
)

// The session token commands and the verifier against what the database holds: a missing database,
// and a registry row that goes away.

// unregister deletes session's registry row behind the app's back.
func (a adminEnv) unregister(session string) {
	a.t.Helper()
	raw, err := sql.Open("sqlite", a.path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec("DELETE FROM crew_registry WHERE session = ?", session); err != nil {
		a.t.Fatal(err)
	}
}

func TestTokenCreateSessionMissingDatabaseIsRefusedLikeRotate(t *testing.T) {
	a := newAdmin(t)
	wantCode, _, rotateErrs := a.run("token", "rotate", "--session", "s1")
	code, out, errs := a.run("token", "create", "--session", "s1")
	if code != wantCode || out != "" || tokenRE.MatchString(errs) {
		t.Errorf("create: code=%d out=%d bytes err=%q, want rotate's exit %d and no output", code, len(out), errs, wantCode)
	}
	const missing = "no database at the configured path"
	if !strings.Contains(rotateErrs, missing) || !strings.Contains(errs, missing) || strings.Contains(errs, a.path) {
		t.Errorf("create err=%q rotate err=%q, want both to say %q and no path", errs, rotateErrs, missing)
	}
	if _, err := os.Stat(filepath.Dir(a.path)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the database's directory: %v, want nothing created", err)
	}
}

func TestTokenRotateUnregisteredSaysSo(t *testing.T) {
	a := registered(t, "s1")
	a.create("token", "create", "--session", "s1")
	a.unregister("s1")
	code, out, errs := a.run("token", "rotate", "--session", "s1")
	if code != ExitFailed || out != "" || tokenRE.MatchString(errs) {
		t.Fatalf("code=%d out=%d bytes token on stderr=%v, want a refusal and no token", code, len(out), tokenRE.MatchString(errs))
	}
	for _, want := range []string{"s1", "not registered", "registry set"} {
		if !strings.Contains(errs, want) {
			t.Errorf("err=%q, want it to contain %q", errs, want)
		}
	}
}

func TestSessionTokenStaysInvalidAfterItsSessionIsRegisteredAgain(t *testing.T) {
	a := registered(t, "s1")
	token := a.create("token", "create", "--session", "s1")
	a.wantBound(token, "s1")
	a.unregister("s1")
	if _, err := a.verify(token); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("after the row is deleted: err=%v, want auth.ErrInvalid", err)
	}
	if code, _, errs := a.set("s1", "c1", "ps1", "member"); code != ExitOK {
		t.Fatalf("registry set: code=%d err=%q", code, errs)
	}
	if _, err := a.verify(token); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("after the session is registered again: err=%v, want auth.ErrInvalid", err)
	}
}
