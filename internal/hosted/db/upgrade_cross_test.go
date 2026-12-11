package db_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// v8Database builds a database at schema 8 from the shipped migrations 0001 to 0008, holding a
// two-session crew, a root and a short ack that names it, and the ack's reader's cursor.
func v8Database(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bus.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	for _, f := range []string{"0001_init", "0002_urgency", "0003_tokens", "0004_outbox", "0005_stuck", "0006_crew", "0007_channel", "0008_duet_portal"} {
		body, err := os.ReadFile(filepath.Join("migrations", f+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	const ts = "2026-10-01T00:00:00.000000000Z"
	const insMsg = `INSERT INTO crew_messages (crew, writer, id, rev, kind, to_session, scope, needs, class, due, eta, re, re_id, dep, sup,
		model, by_name, via, body, detail, created, state) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	for _, s := range []struct {
		q    string
		args []any
	}{
		{"INSERT INTO crew_registry (session, crew, prefix, role) VALUES (?, ?, ?, ?)", []any{"a", "crew", "aa", "lead"}},
		{"INSERT INTO crew_registry (session, crew, prefix, role) VALUES (?, ?, ?, ?)", []any{"b", "crew", "bb", "member"}},
		{insMsg, []any{"crew", "a", "aa-1", 1, "task", "b", "s", "none", "", ts, ts, "", "", "", "", "", "a", "", "body", "", ts, "open"}},
		{insMsg, []any{"crew", "b", "", 0, "ack", "a", "s", "none", "", ts, ts, "aa-1@1", "aa-1", "", "", "", "b", "", "body", "", ts, ""}},
		{"INSERT INTO crew_cursors (crew, reader, lane, acked) VALUES (?, ?, ?, ?)", []any{"crew", "b", bus.LaneDirect, 1}},
		{"PRAGMA user_version = 8", nil},
	} {
		if _, err := raw.Exec(s.q, s.args...); err != nil {
			t.Fatalf("%s: %v", s.q, err)
		}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMigration0009KeepsCrewRows: upgrading a schema-8 database keeps every crew row and cursor, with
// no recipient crew on the rows, adds the to_crew index and lands on schema 9.
func TestMigration0009KeepsCrewRows(t *testing.T) {
	path := v8Database(t)
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, path); v != 9 {
		t.Fatalf("user_version = %d, want 9", v)
	}
	tx(t, d, func(x bus.Tx) error {
		root, found, err := x.CrewAt("crew", "aa-1", 1)
		eqs(t, "the root after the upgrade", []any{root.Writer, root.Kind, root.To, root.State, root.ToCrew, found, err},
			[]any{"a", bus.MsgTask, "b", bus.StateRootOpen, "", true, nil})
		ack, found, err := x.CrewLatestShort("crew", "b", bus.MsgAck, "aa-1@1")
		eqs(t, "the ack after the upgrade", []any{ack.Writer, ack.To, ack.Re, ack.ToCrew, found, err},
			[]any{"b", "a", "aa-1@1", "", true, nil})
		n, err := x.CrewCursor("crew", "b", bus.LaneDirect)
		eqs(t, "the cursor after the upgrade", []any{n, err}, []any{int64(1), nil})
		return nil
	})
	_ = d.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	var name string
	if err := raw.QueryRow("SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'crew_messages_by_to_crew'").Scan(&name); err != nil {
		t.Errorf("index crew_messages_by_to_crew is missing after the upgrade: %v", err)
	}
}
