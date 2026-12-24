package db_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// v7Database builds a database at schema 7 from the shipped migrations 0001 to 0007, holding a
// live node, a revoked node of the same name, a desk starter and a desk human token.
func v7Database(t *testing.T) string {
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
	for _, f := range []string{"0001_init", "0002_urgency", "0003_tokens", "0004_outbox", "0005_stuck", "0006_crew", "0007_channel"} {
		body, err := os.ReadFile(filepath.Join("migrations", f+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	for _, s := range []string{
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created, last_used) VALUES ('ci-1', 'node', 'crew', 'yhn_aaaa', 'hash-live', '2026-10-01T00:00:00.000000000Z', '2026-10-02T00:00:00.000000000Z')",
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created, revoked) VALUES ('ci-1', 'node', 'crew', 'yhn_bbbb', 'hash-old', '2026-09-01T00:00:00.000000000Z', '2026-09-30T00:00:00.000000000Z')",
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created) VALUES ('mac', 'desk-starter', '', 'yhd_cccc', 'hash-starter', '2026-10-03T00:00:00.000000000Z')",
		"INSERT INTO desk_tokens (hash, created) VALUES ('hash-desk', '2026-10-04T00:00:00.000000000Z')",
		"PRAGMA user_version = 7",
	} {
		if _, err := raw.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMigration0008KeepsEveryTokenRow: upgrading a live schema-7 database keeps each row with its
// kind, swarm, hash and revoked state, recreates the indexes and lands on schema 10.
func TestMigration0008KeepsEveryTokenRow(t *testing.T) {
	path := v7Database(t)
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, path); v != 10 {
		t.Fatalf("user_version = %d, want 10", v)
	}
	checkUpgradedRows(t, d)
	_ = d.Close()
	checkUpgradedIndexes(t, path)
}

func checkUpgradedNodes(t *testing.T, d *db.DB) {
	t.Helper()
	n, ok, _ := d.NodeByHash("hash-live")
	if !ok || n.Name != "ci-1" || n.Swarm != "crew" || !n.Revoked.IsZero() || n.LastUsed.IsZero() {
		t.Fatalf("the live node after the upgrade: %+v ok=%v", n, ok)
	}
	old, ok, _ := d.NodeByHash("hash-old")
	if !ok || old.Revoked.IsZero() || old.Swarm != "crew" {
		t.Fatalf("the revoked node after the upgrade: %+v ok=%v", old, ok)
	}
}

func checkUpgradedRows(t *testing.T, d *db.DB) {
	t.Helper()
	checkUpgradedNodes(t, d)
	if s, ok, _ := d.StarterByHash("hash-starter"); !ok || s.Name != "mac" || !s.Revoked.IsZero() {
		t.Fatalf("the desk starter after the upgrade: %+v ok=%v", s, ok)
	}
	if _, ok, _ := d.DeskByHash("hash-desk"); !ok {
		t.Fatal("the desk human token is gone")
	}
	if rows, _ := d.ListTokens(); len(rows) != 3 {
		t.Fatalf("%d token rows after the upgrade, want 3", len(rows))
	}
}

func checkUpgradedIndexes(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	for _, idx := range []string{"tokens_live_name", "tokens_live_duet_portal"} {
		var name string
		if err := raw.QueryRow("SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'tokens' AND name = ?", idx).Scan(&name); err != nil {
			t.Errorf("index %s is missing after the upgrade: %v", idx, err)
		}
	}
	// The live-name index and the hash uniqueness still refuse duplicates.
	const ins = "INSERT INTO tokens (name, kind, swarm, shown, hash, created) VALUES (?, 'node', 'crew', 'yhn_dddd', ?, '2026-10-05T00:00:00.000000000Z')"
	if _, err := raw.Exec(ins, "ci-1", "hash-new"); err == nil {
		t.Error("a second live token named ci-1 was accepted")
	}
	if _, err := raw.Exec(ins, "ci-9", "hash-live"); err == nil {
		t.Error("a repeated hash was accepted")
	}
}

// v8Database builds a database at schema 8 from the shipped migrations 0001 to 0008, holding a
// live node, a desk starter and a Duet portal row.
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
	for _, s := range []string{
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created, last_used) VALUES ('ci-1', 'node', 'crew', 'yhn_aaaa', 'hash-live', '2026-10-01T00:00:00.000000000Z', '2026-10-02T00:00:00.000000000Z')",
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created) VALUES ('mac', 'desk-starter', '', 'yhd_cccc', 'hash-starter', '2026-10-03T00:00:00.000000000Z')",
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created) VALUES ('portal', 'duet-portal', '', 'yhq_dddd', 'hash-portal', '2026-10-04T00:00:00.000000000Z')",
		"PRAGMA user_version = 8",
	} {
		if _, err := raw.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMigration0009KeepsTokens: upgrading a live schema-8 database keeps the node, the desk starter
// and the Duet portal row, each with an empty session, and lands on schema 10.
func TestMigration0009KeepsTokens(t *testing.T) {
	path := v8Database(t)
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, path); v != 10 {
		t.Fatalf("user_version = %d, want 10", v)
	}
	checkV9Rows(t, d)
	_ = d.Close()
	checkAllSessionsEmpty(t, path)
}

// checkV9Node checks the live node after the upgrade from schema 8: its fields, an empty session and
// its last-used time.
func checkV9Node(t *testing.T, d *db.DB) {
	t.Helper()
	n, ok, _ := d.NodeByHash("hash-live")
	if !ok || n.Name != "ci-1" || n.Swarm != "crew" || n.Session != "" || n.LastUsed.IsZero() {
		t.Errorf("the node after the upgrade: %+v ok=%v", n, ok)
	}
}

// checkV9Rows checks the node, the desk starter, the Duet portal row and the row count after
// the upgrade from schema 8.
func checkV9Rows(t *testing.T, d *db.DB) {
	t.Helper()
	checkV9Node(t, d)
	if s, ok, _ := d.StarterByHash("hash-starter"); !ok || s.Name != "mac" {
		t.Errorf("the desk starter after the upgrade: %+v ok=%v", s, ok)
	}
	if p, ok, _ := d.LiveDuetPortal(); !ok || p.Hash != "hash-portal" {
		t.Errorf("the Duet portal row after the upgrade: %+v ok=%v", p, ok)
	}
	if rows, _ := d.ListTokens(); len(rows) != 3 {
		t.Errorf("%d token rows after the upgrade, want 3", len(rows))
	}
}

// checkAllSessionsEmpty reads the file directly: every token row has an empty session.
func checkAllSessionsEmpty(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	var bound int
	if err := raw.QueryRow("SELECT count(*) FROM tokens WHERE session = ''").Scan(&bound); err != nil || bound != 3 {
		t.Errorf("rows with session = '': %d err=%v, want all 3", bound, err)
	}
}

// TestNoOtherMigrationReferencesTokens: the table rebuild in 0008 drops and renames `tokens`, so
// no earlier table, view or trigger may name it (a foreign key or trigger would break or dangle).
func TestNoOtherMigrationReferencesTokens(t *testing.T) {
	d, path := openTemp(t)
	_ = d.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	rows, err := raw.Query("SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_master")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var typ, name, tbl, def string
		if err := rows.Scan(&typ, &name, &tbl, &def); err != nil {
			t.Fatal(err)
		}
		if tbl == "tokens" {
			continue // tokens' own indexes
		}
		if strings.Contains(strings.ToLower(def), "tokens") && !strings.Contains(name, "desk_tokens") && tbl != "desk_tokens" {
			t.Errorf("%s %s (table %s) mentions tokens", typ, name, tbl)
		}
	}
}

// TestPartialIndexRefusesASecondLivePortalRow: straight to the table, two live portal rows are
// refused by the partial unique index alone, while a revoked one does not count.
func TestPartialIndexRefusesASecondLivePortalRow(t *testing.T) {
	d, path := openTemp(t)
	_ = d.Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	ins := "INSERT INTO tokens (name, kind, swarm, shown, hash, created, revoked) VALUES (?, 'duet-portal', '', 'yhq_aaaa', ?, '2026-10-01T00:00:00.000000000Z', ?)"
	if _, err := raw.Exec(ins, "p1", "hq1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(ins, "p2", "hq2", ""); err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Fatalf("a second live portal row: err=%v, want a UNIQUE failure", err)
	}
	if _, err := raw.Exec(ins, "p3", "hq3", "2026-10-02T00:00:00.000000000Z"); err != nil {
		t.Fatalf("a revoked portal row was refused: %v", err)
	}
}
