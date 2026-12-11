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

// A session token is a node token bound to one registry row (schema 9). These tests pin the
// store's side: the binding, the one live token per session, and the writer_auth column.

func TestSessionTokenRoundTrip(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	must(t, d.InsertSessionNode("s1", "s1", "yhn_abcd", "hash-s1", t0))
	n, ok, err := d.NodeByHash("hash-s1")
	if err != nil || !ok {
		t.Fatalf("NodeByHash: ok=%v err=%v", ok, err)
	}
	if n.Swarm != "c1" || n.Session != "s1" || n.Name != "s1" {
		t.Errorf("the session token's row = %+v, want Name s1, Swarm c1 (the session's crew), Session s1", n)
	}
}

func TestSessionTokenNeedsRegistry(t *testing.T) {
	d, _ := openTemp(t)
	before, _ := d.ListTokens()
	err := d.InsertSessionNode("ghost", "ghost", "yhn_abcd", "hash-ghost", t0)
	if !errors.Is(err, bus.ErrNotFound) {
		t.Errorf("a session that is not registered: %v, want bus.ErrNotFound", err)
	}
	after, _ := d.ListTokens()
	if len(after) != len(before) {
		t.Errorf("%d token rows after a refused mint, want %d", len(after), len(before))
	}
	if _, ok, _ := d.NodeByHash("hash-ghost"); ok {
		t.Error("a token was stored for an unregistered session")
	}
}

func TestSessionTokenOneLivePerSession(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	must(t, d.InsertSessionNode("s1", "s1", "yhn_aaaa", "hash-1", t0))
	err := d.InsertSessionNode("s1-b", "s1", "yhn_bbbb", "hash-2", t0.Add(time.Minute))
	if !errors.Is(err, bus.ErrConflict) {
		t.Errorf("a second live token for s1: %v, want bus.ErrConflict", err)
	}
	if _, ok, _ := d.NodeByHash("hash-2"); ok {
		t.Error("the refused second token was stored")
	}
	if revoked, err := d.Revoke("s1", t0.Add(2*time.Minute)); err != nil || !revoked {
		t.Fatalf("Revoke(s1) = %v, %v", revoked, err)
	}
	if err := d.InsertSessionNode("s1-b", "s1", "yhn_bbbb", "hash-2", t0.Add(3*time.Minute)); err != nil {
		t.Errorf("a new token after the first was revoked: %v", err)
	}
}

func TestCrewTokenHasNoSession(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.InsertNode("n", "c1", "yhn_abcd", "hash-n", t0))
	n, ok, err := d.NodeByHash("hash-n")
	if err != nil || !ok || n.Session != "" {
		t.Errorf("a crew token's row = %+v ok=%v err=%v, want Session empty", n, ok, err)
	}
}

func TestRegisteredSession(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleLead)))
	r, ok, err := d.RegisteredSession("s1")
	eqs(t, "RegisteredSession(s1)", []any{r, ok, err}, []any{reg("s1", "c1", "ss", bus.RoleLead), true, nil})
	_, ok, err = d.RegisteredSession("zz")
	eqs(t, "RegisteredSession(zz)", []any{ok, err}, []any{false, nil})
}

func TestRotateSessionNodeAtomic(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	must(t, d.InsertSessionNode("s1-pro", "s1", "yhn_aaaa", "hash-old", t0))
	revoked, err := d.RotateSessionNode("s1", "yhn_bbbb", "hash-new", t0.Add(time.Hour))
	if err != nil || revoked != "s1-pro" {
		t.Fatalf("RotateSessionNode = %q, %v, want the old name s1-pro", revoked, err)
	}
	wantOldRowRevoked(t, d)
	wantNewRowLive(t, d)
}

// wantOldRowRevoked reports an error unless the row stored under hash-old is revoked.
func wantOldRowRevoked(t *testing.T, d *db.DB) {
	t.Helper()
	old, ok, err := d.NodeByHash("hash-old")
	if err != nil || !ok || old.Revoked.IsZero() {
		t.Errorf("the old row = %+v ok=%v err=%v, want it revoked", old, ok, err)
	}
}

// wantNewRowLive fails unless the row stored under hash-new is live, then reports an error unless
// it carries the name, session and swarm of the rotated token.
func wantNewRowLive(t *testing.T, d *db.DB) {
	t.Helper()
	fresh, ok, err := d.NodeByHash("hash-new")
	if err != nil || !ok || !fresh.Revoked.IsZero() {
		t.Fatalf("the new row = %+v ok=%v err=%v, want it live", fresh, ok, err)
	}
	if fresh.Name != "s1-pro" || fresh.Session != "s1" || fresh.Swarm != "c1" {
		t.Errorf("the new row = %+v, want Name s1-pro, Session s1, Swarm c1", fresh)
	}
}

func TestRotateSessionNodeNoLive(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	before, _ := d.ListTokens()
	if _, err := d.RotateSessionNode("s1", "yhn_bbbb", "hash-new", t0); !errors.Is(err, bus.ErrNotFound) {
		t.Errorf("a rotate with no live token: %v, want bus.ErrNotFound", err)
	}
	after, _ := d.ListTokens()
	if len(after) != len(before) {
		t.Errorf("%d token rows after a refused rotate, want %d", len(after), len(before))
	}
	if _, ok, _ := d.NodeByHash("hash-new"); ok {
		t.Error("a token was stored by a refused rotate")
	}
}

func TestListTokensSession(t *testing.T) {
	d, _ := openTemp(t)
	must(t, d.SetRegistry(reg("s1", "c1", "ss", bus.RoleMember)))
	must(t, d.InsertSessionNode("s1", "s1", "yhn_aaaa", "hash-s1", t0))
	must(t, d.InsertNode("ci-1", "c1", "yhn_bbbb", "hash-ci", t0.Add(time.Minute)))
	rows, err := d.ListTokens()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.Name] = r.Session
	}
	if len(got) != 2 || got["s1"] != "s1" || got["ci-1"] != "" {
		t.Errorf("Session by name = %v, want s1 for the session token and empty for the crew token", got)
	}
}

func TestCrewMessageWriterVerifiedRoundTrip(t *testing.T) {
	d, _ := openTemp(t)
	proven := cmsg("crew", "a", "aa-1", 1, bus.MsgTask)
	proven.WriterVerified = true
	claimed := cmsg("crew", "a", "aa-2", 1, bus.MsgTask)
	claimed.WriterVerified = false
	put(t, d, proven)
	put(t, d, claimed)
	tx(t, d, func(x bus.Tx) error {
		for _, c := range []struct {
			id   string
			want bool
		}{{"aa-1", true}, {"aa-2", false}} {
			got, found, err := x.CrewLatest("crew", c.id)
			if err != nil || !found || got.WriterVerified != c.want {
				t.Errorf("CrewLatest(%s): WriterVerified=%v found=%v err=%v, want %v", c.id, got.WriterVerified, found, err, c.want)
			}
		}
		page, err := x.CrewInbox(bus.InboxRead{Crew: "crew", Reader: "b", Limit: 10, Scan: 1000})
		if err != nil || len(page.Messages) != 2 {
			t.Fatalf("CrewInbox: %d messages, err=%v, want 2", len(page.Messages), err)
		}
		eqs(t, "WriterVerified read through the inbox",
			[]bool{page.Messages[0].WriterVerified, page.Messages[1].WriterVerified}, []bool{true, false})
		return nil
	})
}

func TestCrewMessagesWriterAuthImmutable(t *testing.T) {
	d, path := openTemp(t)
	put(t, d, cmsg("crew", "a", "aa-1", 1, bus.MsgTask))
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_, err = raw.Exec("UPDATE crew_messages SET writer_auth = 'token'")
	if err == nil || !strings.Contains(err.Error(), "crew messages are append-only") {
		t.Errorf("an update of writer_auth: err=%v, want the append-only refusal", err)
	}
}
