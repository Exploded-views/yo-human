package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

type migration struct {
	version int
	name    string
	sql     string
}

// loadMigrations reads migrations/NNNN_name.sql, in version order. Versions must run 1, 2, 3...
func loadMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("db: read migrations: %w", err)
	}
	var ms []migration
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		v, convErr := strconv.Atoi(prefix)
		if !ok || convErr != nil {
			return nil, fmt.Errorf("db: migration %q is not named NNNN_name.sql", e.Name())
		}
		body, err := fs.ReadFile(migrationFS, "migrations/"+e.Name())
		if err != nil {
			return nil, fmt.Errorf("db: read migration %s: %w", e.Name(), err)
		}
		ms = append(ms, migration{version: v, name: e.Name(), sql: string(body)})
	}
	sort.Slice(ms, func(i, j int) bool { return ms[i].version < ms[j].version })
	for i, m := range ms {
		if m.version != i+1 {
			return nil, fmt.Errorf("db: migration %s: versions must run 1, 2, 3 without a gap", m.name)
		}
	}
	return ms, nil
}

// migrate brings the database to the latest user_version in one transaction (one commit, one
// fsync). A database newer than this binary is refused. made reports that this call created the
// schema, in a database that had none.
func migrate(ctx context.Context, d *sql.DB) (made bool, err error) {
	ms, err := loadMigrations()
	if err != nil {
		return false, err
	}
	return migrateWith(ctx, d, ms)
}

// migrationCommitted is a test seam: nil in production, a test sets it to count commits.
var migrationCommitted func()

// migrateWith applies every migration above the current user_version, in order, in one
// transaction: all of them or none, and the version moves only with the commit. made is true only
// when that commit succeeded and started from version 0.
func migrateWith(ctx context.Context, d *sql.DB, ms []migration) (made bool, err error) {
	// Fast path: no transaction, so an open of a current database never waits for a writer.
	var cur int
	if err := d.QueryRowContext(ctx, "PRAGMA user_version").Scan(&cur); err != nil {
		return false, fmt.Errorf("db: read user_version: %w", err)
	}
	if cur > len(ms) {
		return false, fmt.Errorf("db: schema version %d is newer than this binary's %d", cur, len(ms))
	}
	if cur == len(ms) {
		return false, nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("db: migrate: %w", err)
	}
	made, err = applyPending(ctx, tx, ms)
	if err != nil {
		_ = tx.Rollback()
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("db: migrate: %w", err)
	}
	if migrationCommitted != nil {
		migrationCommitted()
	}
	return made, nil
}

// applyPending re-reads user_version under the write lock (the connection begins IMMEDIATE):
// another process may have migrated since the fast-path read. It then runs every migration above
// it and sets user_version, all inside the caller's transaction. fromNothing reports that it ran
// them from version 0.
func applyPending(ctx context.Context, tx *sql.Tx, ms []migration) (fromNothing bool, err error) {
	var have int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&have); err != nil {
		return false, fmt.Errorf("db: read user_version: %w", err)
	}
	if have > len(ms) {
		return false, fmt.Errorf("db: schema version %d is newer than this binary's %d", have, len(ms))
	}
	if have == len(ms) {
		return false, nil
	}
	for _, m := range ms[have:] {
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return false, fmt.Errorf("db: migration %s: %w", m.name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", ms[len(ms)-1].version)); err != nil {
		return false, fmt.Errorf("db: set user_version: %w", err)
	}
	return have == 0, nil
}
