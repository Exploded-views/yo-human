package db_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// A session token follows its registry row: rotate reads the row, and a row that was removed does
// not give its old token back when the session is registered again.

const unregisterS1 = "DELETE FROM crew_registry WHERE session = 's1'"

// s1WithToken is a database where s1 is registered in c1 and holds the live token hash-old.
func s1WithToken(t *testing.T) (*db.DB, string) {
	t.Helper()
	d, path := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	must(t, d.InsertSessionNode("s1", "s1", "yhn_aaaa", "hash-old", t0))
	return d, path
}

// wantLive reports an error unless the token stored under hash is live.
func wantLive(t *testing.T, d *db.DB, hash string) {
	t.Helper()
	n, ok, err := d.NodeByHash(hash)
	if err != nil || !ok || !n.Revoked.IsZero() {
		t.Errorf("%s: row = %+v ok=%v err=%v, want it live", hash, n, ok, err)
	}
}

func TestRotateSessionNodeUnregisteredChangesNothing(t *testing.T) {
	d, path := s1WithToken(t)
	rawExec(t, path, unregisterS1)
	_, err := d.RotateSessionNode("s1", "yhn_bbbb", "hash-new", t0.Add(time.Hour))
	if !errors.Is(err, bus.ErrNotFound) {
		t.Errorf("a rotate for an unregistered session: %v, want bus.ErrNotFound", err)
	}
	wantLive(t, d, "hash-old")
	if _, ok, _ := d.NodeByHash("hash-new"); ok {
		t.Error("a token was stored by a refused rotate")
	}
}

func TestRotateSessionNodeTakesTheCrewFromTheRegistry(t *testing.T) {
	d, path := s1WithToken(t)
	rawExec(t, path, "UPDATE crew_registry SET crew = 'c2' WHERE session = 's1'")
	if _, err := d.RotateSessionNode("s1", "yhn_bbbb", "hash-new", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	n, ok, err := d.NodeByHash("hash-new")
	if err != nil || !ok || n.Swarm != "c2" || n.Session != "s1" || n.Name != "s1" {
		t.Errorf("the new row = %+v ok=%v err=%v, want Name s1, Session s1, Swarm c2", n, ok, err)
	}
}

func TestRotateSessionNodeFailedInsertKeepsTheOldToken(t *testing.T) {
	d, _ := s1WithToken(t)
	must(t, d.InsertNode("other", "c1", "yhn_cccc", "hash-taken", t0))
	if _, err := d.RotateSessionNode("s1", "yhn_bbbb", "hash-taken", t0.Add(time.Hour)); err == nil {
		t.Fatal("a rotate onto another token's hash succeeded")
	}
	wantLive(t, d, "hash-old")
	wantLive(t, d, "hash-taken")
}

func TestRegisteringARemovedSessionAgainRevokesItsOldToken(t *testing.T) {
	d, path := s1WithToken(t)
	rawExec(t, path, unregisterS1)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	n, ok, err := d.NodeByHash("hash-old")
	if err != nil || !ok || n.Revoked.IsZero() {
		t.Errorf("the old row = %+v ok=%v err=%v, want it revoked", n, ok, err)
	}
}

func TestSetRegistryOnARegisteredSessionKeepsItsToken(t *testing.T) {
	d, _ := s1WithToken(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleLead)))
	wantLive(t, d, "hash-old")
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleLead)))
	wantLive(t, d, "hash-old")
}

func TestRotateSessionNodeReportsARegistryReadFailure(t *testing.T) {
	d, path := s1WithToken(t)
	rawExec(t, path, "DROP TABLE crew_registry")
	_, err := d.RotateSessionNode("s1", "yhn_bbbb", "hash-new", t0.Add(time.Hour))
	if err == nil || errors.Is(err, bus.ErrNotFound) {
		t.Errorf("a rotate with no registry table: %v, want a plain store error", err)
	}
	wantLive(t, d, "hash-old")
}

func TestSetRegistryThatCannotRevokeRegistersNothing(t *testing.T) {
	d, path := s1WithToken(t)
	rawExec(t, path, unregisterS1,
		"CREATE TRIGGER no_revoke BEFORE UPDATE ON tokens BEGIN SELECT RAISE(ABORT, 'refused'); END")
	if err := d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)); err == nil {
		t.Fatal("registered although the old token could not be revoked")
	}
	if _, found, err := d.RegisteredSession("s1"); found || err != nil {
		t.Errorf("RegisteredSession(s1) found=%v err=%v, want no row", found, err)
	}
	wantLive(t, d, "hash-old")
}

func TestRotateSessionNodeTellsUnregisteredFromNoLiveToken(t *testing.T) {
	d, _ := openTemp(t)
	_, err := d.RotateSessionNode("ghost", "yhn_bbbb", "hash-new", t0)
	if !errors.Is(err, db.ErrSessionUnregistered) || !errors.Is(err, bus.ErrNotFound) {
		t.Errorf("no registry row and no token: %v, want ErrSessionUnregistered and bus.ErrNotFound", err)
	}
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	_, err = d.RotateSessionNode("s1", "yhn_bbbb", "hash-new", t0)
	if !errors.Is(err, bus.ErrNotFound) || errors.Is(err, db.ErrSessionUnregistered) {
		t.Errorf("registered with no live token: %v, want bus.ErrNotFound only", err)
	}
}

func TestTokensRefuseADeskStarterWithASession(t *testing.T) {
	_, path := openTemp(t)
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_, err = raw.Exec(`INSERT INTO tokens (name, kind, swarm, shown, hash, created, session)
		VALUES ('mac', 'desk-starter', '', 'yhd_abcd', 'h1', '2026-10-28T09:30:00.000000000Z', 's1')`)
	if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
		t.Errorf("a desk starter bound to a session: err=%v, want the CHECK refusal", err)
	}
}
