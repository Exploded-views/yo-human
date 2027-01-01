package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// ErrPrefixTaken is what SetRegistry returns for a prefix another session owns.
var ErrPrefixTaken = errors.New("db: that prefix belongs to another session")

// ErrSessionFixed is what SetRegistry returns for a session already registered under another
// crew or prefix: a session has one crew and one prefix for good, only its role may change.
var ErrSessionFixed = errors.New("db: that session is already registered under another crew or prefix")

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const (
	bySession = `SELECT session, crew, prefix, role FROM crew_registry WHERE session = ?`
	byPrefix  = `SELECT session, crew, prefix, role FROM crew_registry WHERE prefix = ?`
)

func registeredBy(ctx context.Context, q queryRower, query, value string) (bus.Registered, bool, error) {
	var r bus.Registered
	err := q.QueryRowContext(ctx, query, value).Scan(&r.Session, &r.Crew, &r.Prefix, &r.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return bus.Registered{}, false, nil
	}
	if err != nil {
		return bus.Registered{}, false, fmt.Errorf("db: read registry: %w", err)
	}
	return r, true, nil
}

// Registered finds a session by name, in any crew.
func (x *txn) Registered(session string) (bus.Registered, bool, error) {
	return registeredBy(x.ctx, x.tx, bySession, session)
}

// SetRegistry registers a session, or changes the role of one already registered with the same
// crew and prefix. A prefix another session owns is ErrPrefixTaken; a session with another crew or
// prefix is ErrSessionFixed. A session that gets a new row has any live token revoked: one left
// from a removed row does not come back. A role change or a repeated row touches no token. The
// check, the revocation and the write share one write transaction.
func (d *DB) SetRegistry(r bus.Registered) error {
	ctx := context.Background()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: set registry: %w", err)
	}
	if err := setRegistry(ctx, tx, r); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: set registry: %w", err)
	}
	return nil
}

func setRegistry(ctx context.Context, tx *sql.Tx, r bus.Registered) error {
	cur, found, err := registeredBy(ctx, tx, bySession, r.Session)
	if err != nil {
		return err
	}
	if found && (cur.Crew != r.Crew || cur.Prefix != r.Prefix) {
		return ErrSessionFixed
	}
	if !found {
		if err := admitNew(ctx, tx, r); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO crew_registry (session, crew, prefix, role) VALUES (?, ?, ?, ?)
		ON CONFLICT (session) DO UPDATE SET role = excluded.role`, r.Session, r.Crew, r.Prefix, r.Role)
	if err != nil {
		return fmt.Errorf("db: set registry: %w", err)
	}
	return nil
}

// admitNew prepares for a session's new row: its prefix must be free, and a live token still bound
// to the session is revoked.
func admitNew(ctx context.Context, tx *sql.Tx, r bus.Registered) error {
	if err := prefixFree(ctx, tx, r.Prefix); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tokens SET revoked = ? WHERE session = ? AND kind = 'node' AND revoked = ''`,
		fmtTime(time.Now().UTC()), r.Session); err != nil {
		return fmt.Errorf("db: set registry: revoke the session's old token: %w", err)
	}
	return nil
}

func prefixFree(ctx context.Context, tx *sql.Tx, prefix string) error {
	_, taken, err := registeredBy(ctx, tx, byPrefix, prefix)
	if err == nil && taken {
		err = ErrPrefixTaken
	}
	return err
}

// ListRegistry returns every registered session, in session order.
func (d *DB) ListRegistry() ([]bus.Registered, error) {
	rows, err := d.sql.QueryContext(context.Background(), `SELECT session, crew, prefix, role FROM crew_registry ORDER BY session`)
	if err != nil {
		return nil, fmt.Errorf("db: list registry: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []bus.Registered
	for rows.Next() {
		var r bus.Registered
		if err := rows.Scan(&r.Session, &r.Crew, &r.Prefix, &r.Role); err != nil {
			return nil, fmt.Errorf("db: list registry: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
