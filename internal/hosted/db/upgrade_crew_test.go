package db_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// The upgrade from schema 8 of a bus that already carries crew messages: nothing of them changes, they
// read as claimed, they stay append-only, and an upgrade that stops half way leaves schema 8.

// v8Insert writes a crew message with the schema-8 columns.
const v8Insert = `INSERT INTO crew_messages (crew, writer, id, rev, kind, to_session, scope, needs, class, due, eta,
	re, re_id, dep, sup, model, by_name, via, body, detail, created, state)
	VALUES ('crew', ?, ?, ?, ?, ?, 'repo#1', ?, '', ?, ?, ?, ?, '', '', '', ?, ?, ?, ?, '2026-10-05T00:00:00.000000000Z', ?)`

// v8WithCrew is v8Database with a crew: sessions a and b, two revs of aa-1, b's ack of the second,
// b's root bb-1 sent by a via b, and one cursor.
func v8WithCrew(t *testing.T) string {
	t.Helper()
	path := v8Database(t)
	raw := rawOpen(t, path)
	defer func() { _ = raw.Close() }()
	const due, eta = "2026-10-06T00:00:00.000000000Z", "2026-10-07T00:00:00.000000000Z"
	// writer, id, rev, kind, to, needs, due, eta, re, re_id, by, via, body, detail, state
	for _, row := range [][]any{
		{"a", "aa-1", 1, "task", "b", "none", due, eta, "", "", "a", "", "first words", "", "superseded"},
		{"a", "aa-1", 2, "task", "b", "none", due, eta, "", "", "a", "", "new words", "line one\nline two", "acked"},
		{"b", "", 0, "ack", "a", "", "", "", "aa-1@2", "aa-1", "b", "", "got it", "", ""},
		{"b", "bb-1", 1, "info", "a", "none", "", "", "", "", "a", "b", "fyi", "", "open"},
	} {
		if _, err := raw.Exec(v8Insert, row...); err != nil {
			t.Fatalf("insert %v: %v", row, err)
		}
	}
	rawExec(t, path,
		"INSERT INTO crew_registry (session, crew, prefix, role) VALUES ('a', 'crew', 'aa', 'lead'), ('b', 'crew', 'bb', 'member')",
		"INSERT INTO crew_cursors (crew, reader, lane, acked) VALUES ('crew', 'b', 'direct', 2)")
	return path
}

func rawOpen(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// dump is every crew message over the schema-8 columns in seq order, then every registry and
// cursor row, read on a query-only connection of its own.
func dump(t *testing.T, path string) []string {
	t.Helper()
	raw := rawOpen(t, "file:"+path+"?_pragma=query_only(1)")
	defer func() { _ = raw.Close() }()
	var out []string
	for _, q := range []string{
		`SELECT seq, crew, writer, id, rev, kind, to_session, scope, needs, class, due, eta, re, re_id, dep, sup, model,
			by_name, via, body, detail, created, state FROM crew_messages ORDER BY seq`,
		"SELECT session, crew, prefix, role FROM crew_registry ORDER BY session",
		"SELECT crew, reader, lane, acked FROM crew_cursors ORDER BY crew, reader, lane",
	} {
		out = append(out, dumpRows(t, raw, q)...)
	}
	return out
}

func dumpRows(t *testing.T, raw *sql.DB, query string) []string {
	t.Helper()
	rows, err := raw.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%#v", vals))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// scalar is the one value query returns, as text.
func scalar(t *testing.T, path, query string) string {
	t.Helper()
	raw := rawOpen(t, path)
	defer func() { _ = raw.Close() }()
	var v string
	if err := raw.QueryRow(query).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

// upgrade opens the database, which migrates it, and checks it landed on schema 10.
func upgrade(t *testing.T, path string) *db.DB {
	t.Helper()
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if v := userVersion(t, path); v != 10 {
		t.Fatalf("user_version = %d, want 10", v)
	}
	return d
}

func allClaimed(t *testing.T, path string) {
	t.Helper()
	eqs(t, "rows not marked claimed", scalar(t, path, "SELECT count(*) FROM crew_messages WHERE writer_auth <> 'claimed'"), "0")
}

// latestVerified checks the writer's mark on the latest rev of id, read through the store.
func latestVerified(t *testing.T, d *db.DB, id string, want bool) {
	t.Helper()
	var m bus.CrewMessage
	var found bool
	must(t, d.Tx(context.Background(), func(x bus.Tx) (err error) {
		m, found, err = x.CrewLatest("crew", id)
		return err
	}))
	if !found || m.WriterVerified != want {
		t.Errorf("%s: found %v WriterVerified %v, want %v", id, found, m.WriterVerified, want)
	}
}

func TestMigration0009KeepsCrewMessagesAsClaimed(t *testing.T) {
	path := v8WithCrew(t)
	before := dump(t, path)
	d := upgrade(t, path)
	eqs(t, "the crew's rows after the upgrade", dump(t, path), before)
	latestVerified(t, d, "aa-1", false)
	latestVerified(t, d, "bb-1", false)
	allClaimed(t, path)
	eqs(t, "integrity_check", scalar(t, path, "PRAGMA integrity_check"), "ok")

	var seq int64
	must(t, d.Tx(context.Background(), func(x bus.Tx) (err error) {
		seq, err = x.CrewInsert(bus.CrewMessage{Crew: "crew", Writer: "a", ID: "aa-2", Rev: 1, Kind: bus.MsgInfo, To: "b",
			Needs: "none", By: "a", Body: "after", Created: t0, State: bus.StateRootOpen, WriterVerified: true})
		return err
	}))
	if seq <= 4 {
		t.Errorf("seq after the upgrade = %d, want above the 4 old rows", seq)
	}
	latestVerified(t, d, "aa-2", true)
	latestVerified(t, d, "aa-1", false)
	latestVerified(t, d, "bb-1", false)
}

// appendOnly checks stmt is refused by the append-only trigger.
func appendOnly(t *testing.T, path, stmt string) {
	t.Helper()
	raw := rawOpen(t, path)
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec(stmt); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Errorf("%s: err=%v, want append-only", stmt, err)
	}
}

func TestMigration0009KeepsCrewMessagesAppendOnly(t *testing.T) {
	path := v8WithCrew(t)
	upgrade(t, path)
	appendOnly(t, path, "UPDATE crew_messages SET body = 'x' WHERE seq = 1")
	appendOnly(t, path, "UPDATE crew_messages SET writer_auth = 'token' WHERE seq = 1")
	appendOnly(t, path, "DELETE FROM crew_messages WHERE seq = 1")
	rawExec(t, path, "UPDATE crew_messages SET state = 'done' WHERE seq = 1")
	eqs(t, "state", scalar(t, path, "SELECT state FROM crew_messages WHERE seq = 1"), "done")
}

// untouchedV8 checks that nothing of a failed upgrade stayed.
func untouchedV8(t *testing.T, path string, before []string) {
	t.Helper()
	if v := userVersion(t, path); v != 8 {
		t.Errorf("user_version = %d, want 8", v)
	}
	eqs(t, "the crew's rows", dump(t, path), before)
	eqs(t, "token rows", scalar(t, path, "SELECT count(*) FROM tokens"), "3")
	eqs(t, "tokens.session columns", scalar(t, path, "SELECT count(*) FROM pragma_table_info('tokens') WHERE name = 'session'"), "0")
	eqs(t, "tokens_new tables", scalar(t, path, "SELECT count(*) FROM sqlite_master WHERE name = 'tokens_new'"), "0")
	appendOnly(t, path, "UPDATE crew_messages SET body = 'x' WHERE seq = 1")
}

func TestAnUpgradeThatStopsLeavesTheOldDatabaseReadable(t *testing.T) {
	path := v8WithCrew(t)
	// The column 0009 adds after it has rebuilt tokens is already there.
	rawExec(t, path, "ALTER TABLE crew_messages ADD COLUMN writer_auth TEXT")
	before := dump(t, path)
	d, err := db.Open(path)
	if err == nil {
		_ = d.Close()
		t.Fatal("the upgrade succeeded over the obstacle")
	}
	if !strings.Contains(err.Error(), "0009") {
		t.Errorf("err = %v, want it to name 0009", err)
	}
	untouchedV8(t, path, before)

	rawExec(t, path, "ALTER TABLE crew_messages DROP COLUMN writer_auth")
	upgrade(t, path)
	eqs(t, "the crew's rows after the retry", dump(t, path), before)
}

// crashImage returns bus.db and its -wal as they are while the whole of 0009 has run and is not
// committed. The one-page cache makes unfinished pages reach the -wal file.
func crashImage(t *testing.T, path string) (main, wal []byte) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("migrations", "0009_session_tokens.sql"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	raw := rawOpen(t, "file:"+path+"?_pragma=journal_mode(WAL)")
	defer func() { _ = raw.Close() }()
	conn, err := raw.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for _, s := range []string{"PRAGMA cache_size = 1", "BEGIN IMMEDIATE", string(body)} {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	main, wal = readFile(t, path), readFile(t, path+"-wal")
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if len(wal) == 0 {
		t.Fatal("the copied -wal is empty: it would prove nothing")
	}
	return main, wal
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// restore writes a crash image, without -shm, into a fresh 0700 directory.
func restore(t *testing.T, main, wal []byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bus.db")
	for name, b := range map[string][]byte{path: main, path + "-wal": wal} {
		if err := os.WriteFile(name, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestAnUpgradeKilledHalfWayStartsAgain(t *testing.T) {
	old := v8WithCrew(t)
	before := dump(t, old)
	main, wal := crashImage(t, old)

	// Reading a copy recovers it, so the upgrade gets a second copy that nothing has touched.
	read := restore(t, main, wal)
	eqs(t, "the crew's rows in the crash image", dump(t, read), before)
	if v := userVersion(t, read); v != 8 {
		t.Errorf("user_version of the crash image = %d, want 8", v)
	}

	path := restore(t, main, wal)
	upgrade(t, path)
	eqs(t, "the crew's rows after the upgrade", dump(t, path), before)
	allClaimed(t, path)
}
