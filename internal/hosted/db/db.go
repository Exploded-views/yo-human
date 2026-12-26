// Package db is hosted mode's SQLite store. It implements bus.Store with database/sql and the
// pure-Go modernc.org/sqlite driver, and is the only place hosted state is written.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"

	_ "modernc.org/sqlite" // the driver, registered as "sqlite"
)

// ErrNotFound is returned when an update names a row that does not exist.
var ErrNotFound = bus.ErrNotFound

// timeLayout is fixed width, so stored times sort as strings. The zero time is stored as "".
const timeLayout = "2006-01-02T15:04:05.000000000Z"

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(timeLayout)
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(timeLayout, s)
}

// DB is the store. It is safe for concurrent use; writers are serialized by the database.
type DB struct {
	sql   *sql.DB
	touch *sql.DB // for the last-used times only: it never waits for a lock
	made  bool    // see New
}

// lockWait is how long a connection waits for a lock another holds.
const lockWait = 5 * time.Second

var _ bus.Store = (*DB)(nil)

// New reports whether this open made the schema: the database held none, whether the file was
// missing or empty. It is false after an upgrade of an older schema, and of two opens of one new
// database at the same time it is true for one. Of two first opens at once of a brand-new file, one
// can also fail with "database is locked".
func (d *DB) New() bool { return d.made }

// Open opens (creating if need be) the database at path and migrates it to the latest schema.
// The parent directory must not be accessible to group or others: a missing one is created
// 0700, and one looser than 0700 is refused.
func Open(path string) (*DB, error) {
	if err := checkDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := checkFile(path); err != nil {
		return nil, err
	}
	// Create the file 0600 before SQLite does, so the WAL and shared-memory files follow.
	f, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("db: create database file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("db: create database file: %w", err)
	}
	raw, err := sql.Open("sqlite", dsn(path, lockWait))
	if err != nil {
		return nil, fmt.Errorf("db: open: %w", err)
	}
	made, err := migrate(context.Background(), raw)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	// A token's last-used time is written before a call, and is only a convenience: waiting for
	// the write lock to store it would delay every call. So it is written at once or not at all.
	touch, err := sql.Open("sqlite", dsn(path, 0))
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("db: open: %w", err)
	}
	touch.SetMaxOpenConns(1)
	return &DB{sql: raw, touch: touch, made: made}, nil
}

// dsn gives every pooled connection WAL, the busy timeout wait, foreign keys, and BEGIN IMMEDIATE.
func dsn(path string, wait time.Duration) string {
	u := url.URL{Path: path}
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", wait.Milliseconds()))
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	return "file:" + u.EscapedPath() + "?" + q.Encode()
}

func checkDir(dir string) error {
	fi, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("db: create data directory: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("db: data directory: %w", err)
	}
	if !fi.IsDir() {
		return errors.New("db: the database's parent is not a directory")
	}
	// Unix only (linux and darwin are the release targets). The other-owner case needs a second user (root) to test, so no test covers it.
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return errors.New("db: data directory is not owned by the current user")
	}
	if fi.Mode().Perm()&^0o700 != 0 {
		return fmt.Errorf("db: data directory is %04o, looser than 0700: run chmod 700 on it", fi.Mode().Perm())
	}
	return nil
}

// checkFile refuses an existing database file that group or others can access.
func checkFile(path string) error {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("db: database file: %w", err)
	}
	if fi.Mode().Perm()&^0o600 != 0 {
		return fmt.Errorf("db: database file is %04o, looser than 0600: run chmod 600 on it", fi.Mode().Perm())
	}
	return nil
}

// Close closes the database.
func (d *DB) Close() error { return errors.Join(d.touch.Close(), d.sql.Close()) }

// Tx runs fn in one transaction, started with BEGIN IMMEDIATE. It commits if fn returns nil and
// rolls back on an error or a panic. A bus.LockWatch in ctx is marked while the begin waits.
func (d *DB) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	return d.transact(ctx, nil, bus.LockWatchOf(ctx), func(x *txn) error { return fn(x) })
}

// Read runs fn in one read-only transaction: it sees one fixed state and waits for no writer. The
// driver starts it with a plain BEGIN, whatever _txlock says. That forbids no write: bus.Reader
// is what keeps fn from writing.
func (d *DB) Read(ctx context.Context, fn func(bus.Reader) error) error {
	return d.transact(ctx, &sql.TxOptions{ReadOnly: true}, nil, func(x *txn) error { return fn(x) })
}

// transact begins a transaction, runs fn in it, and commits it, or rolls it back on an error or a
// panic. watch, if not nil, stays marked when the call was in the begin when it failed, as
// endedWaiting judges it: nearly always that is waiting for the write lock.
func (d *DB) transact(ctx context.Context, opts *sql.TxOptions, watch *bus.LockWatch, fn func(*txn) error) error {
	watch.Set(true)
	t, err := d.sql.BeginTx(ctx, opts)
	watch.Set(err != nil && endedWaiting(err))
	if err != nil {
		return fmt.Errorf("db: begin: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = t.Rollback()
			panic(p)
		}
	}()
	if err := fn(&txn{ctx: ctx, tx: t}); err != nil {
		_ = t.Rollback()
		return err
	}
	if err := t.Commit(); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}

// endedWaiting reports whether a failed begin counts as waiting for the lock: the database stayed
// busy, or the context ended. A context that had already ended before the begin counts too.
func endedWaiting(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	const busy = 5 // SQLITE_BUSY, the low byte of each of its extended codes
	var se interface{ Code() int }
	return errors.As(err, &se) && se.Code()&0xff == busy
}

// txn is one transaction; it implements bus.Tx.
type txn struct {
	ctx context.Context
	tx  *sql.Tx
}

var _ bus.Tx = (*txn)(nil)

// Counts is what Check reports: SQLite's integrity verdict ("ok" when sound) and row counts.
type Counts struct {
	Integrity                                          string
	Items, Decisions, Relays, Events, Messages, Tokens int
}

// Check runs PRAGMA integrity_check and counts rows.
func (d *DB) Check(ctx context.Context) (Counts, error) {
	var c Counts
	var problems []string
	rows, err := d.sql.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return c, fmt.Errorf("db: integrity_check: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return c, fmt.Errorf("db: integrity_check: %w", err)
		}
		problems = append(problems, line)
	}
	if err := rows.Err(); err != nil {
		return c, fmt.Errorf("db: integrity_check: %w", err)
	}
	c.Integrity = "ok"
	if len(problems) != 1 || problems[0] != "ok" {
		c.Integrity = fmt.Sprintf("%d problems reported", len(problems))
	}
	for table, dst := range map[string]*int{"items": &c.Items, "decisions": &c.Decisions, "relays": &c.Relays, "events": &c.Events, "messages": &c.Messages, "tokens": &c.Tokens} {
		if err := d.sql.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(dst); err != nil { //nolint:gosec // table is a literal from the map above
			return c, fmt.Errorf("db: count %s: %w", table, err)
		}
	}
	return c, nil
}

// IsConflict reports whether err is a UNIQUE or PRIMARY KEY violation, the database's refusal
// of a second row where only one may exist.
func IsConflict(err error) bool {
	var se interface{ Code() int }
	if !errors.As(err, &se) {
		return false
	}
	const uniqueViolation, primaryKeyViolation = 2067, 1555
	c := se.Code()
	return c == uniqueViolation || c == primaryKeyViolation
}
