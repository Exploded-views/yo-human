package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// heldWALFile makes a 0600 WAL database with no schema in a 0700 folder, and holds its write lock
// in a transaction on a raw connection.
func heldWALFile(t *testing.T) (string, *sql.Tx) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bus.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", dsn(path, lockWait))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	tx, err := raw.BeginTx(context.Background(), nil) // BEGIN IMMEDIATE
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	return path, tx
}

// migrateHeld runs every migration in the held transaction and commits it.
func migrateHeld(t *testing.T, tx *sql.Tx) {
	t.Helper()
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyPending(context.Background(), tx, ms); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// New is decided under the write lock: an open that read version 0 and then waited while another
// writer made the schema did not make it. The sleep gives the open time to get that far. If it is
// too short, the open finds the schema already there and the test still passes, so it cannot flake.
func TestAnOpenThatWaitedForTheSchemaIsNotNew(t *testing.T) {
	path, tx := heldWALFile(t)
	var d *DB
	var openErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		d, openErr = Open(path)
	}()
	time.Sleep(300 * time.Millisecond)
	migrateHeld(t, tx)
	<-done
	if openErr != nil {
		t.Fatalf("Open: %v", openErr)
	}
	defer func() { _ = d.Close() }()
	if d.New() {
		t.Error("New() = true for an open that waited while another writer made the schema")
	}
}
