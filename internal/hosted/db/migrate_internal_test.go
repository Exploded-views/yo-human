package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func rawTemp(t *testing.T) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "bus.db"), lockWait))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return raw
}

func version(t *testing.T, d *sql.DB) int {
	t.Helper()
	var v int
	if err := d.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestFreshMigrationCommitsOnce: a fresh database takes every shipped migration in one transaction,
// so one commit (one fsync) however many migrations there are.
func TestFreshMigrationCommitsOnce(t *testing.T) {
	ms, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	commits := 0
	migrationCommitted = func() { commits++ }
	t.Cleanup(func() { migrationCommitted = nil })
	d := rawTemp(t)
	if _, err := migrate(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("%d commits for %d migrations, want 1", commits, len(ms))
	}
	if v := version(t, d); v != len(ms) {
		t.Fatalf("user_version = %d, want %d", v, len(ms))
	}
	if _, err := migrate(context.Background(), d); err != nil || commits != 1 {
		t.Fatalf("a second migrate of a current database: err=%v commits=%d, want no commit", err, commits)
	}
}

// TestFailingMigrationLeavesTheStartingVersion: a bad migration after good ones rolls all of them
// back, with no partial table and the version where it started.
func TestFailingMigrationLeavesTheStartingVersion(t *testing.T) {
	ms := []migration{
		{version: 1, name: "0001_a.sql", sql: "CREATE TABLE a (x INTEGER);"},
		{version: 2, name: "0002_b.sql", sql: "CREATE TABLE b (x INTEGER);"},
		{version: 3, name: "0003_bad.sql", sql: "CREATE TABLE c (x INTEGER); NOT SQL AT ALL;"},
	}
	d := rawTemp(t)
	if _, err := migrateWith(context.Background(), d, ms); err == nil {
		t.Fatal("a failing migration was reported as success")
	}
	if v := version(t, d); v != 0 {
		t.Fatalf("user_version = %d after the failure, want 0", v)
	}
	var n int
	if err := d.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d tables left after the failure, want 0", n)
	}
}

// TestCurrentDatabaseOpensWithoutTheWriteLock: a database already at the latest version is not
// migrated under a write transaction, so a writer holding the lock does not stall the open.
func TestCurrentDatabaseOpensWithoutTheWriteLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	first, err := sql.Open("sqlite", dsn(path, lockWait))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if _, err := migrate(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	holder, err := sql.Open("sqlite", dsn(path, lockWait))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close() })
	tx, err := holder.BeginTx(context.Background(), nil) // BEGIN IMMEDIATE: holds the write lock
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	second, err := sql.Open("sqlite", dsn(path, lockWait))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	start := time.Now()
	if _, err := migrate(context.Background(), second); err != nil {
		t.Fatalf("migrate of a current database behind a writer: %v", err)
	}
	if el := time.Since(start); el > time.Second {
		t.Fatalf("migrate of a current database took %v behind a writer, want no wait", el)
	}
}
