package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// ErrDuetPortalLive is returned when a portal token is minted while one is live and the caller
// did not ask to replace it.
var ErrDuetPortalLive = errors.New("db: a Duet portal token is already live")

// InsertDuetPortal stores the hash of a new Duet portal token (yhq_). Only one is live at a time:
// while one is, the insert is refused with ErrDuetPortalLive, unless replace is set, in which case
// the live one is revoked in the same transaction and its count (0 or 1) is returned. A failed
// insert, for a name already in use among live tokens say, rolls the revoke back.
func (d *DB) InsertDuetPortal(name, shown, hash string, at time.Time, replace bool) (revoked int, err error) {
	ctx := context.Background()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("db: insert duet portal token: %w", err)
	}
	fail := func(err error) (int, error) {
		_ = tx.Rollback()
		return 0, fmt.Errorf("db: insert duet portal token: %w", err)
	}
	var live int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM tokens WHERE kind = 'duet-portal' AND revoked = ''`).Scan(&live); err != nil {
		return fail(err)
	}
	if live > 0 && !replace {
		_ = tx.Rollback()
		return 0, ErrDuetPortalLive
	}
	if live > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE tokens SET revoked = ? WHERE kind = 'duet-portal' AND revoked = ''`, fmtTime(at)); err != nil {
			return fail(err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tokens (name, kind, swarm, shown, hash, created) VALUES (?, 'duet-portal', '', ?, ?, ?)`,
		name, shown, hash, fmtTime(at)); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return live, nil
}

// LiveDuetPortal returns the one live Duet portal token's row, hash included: the verifier
// compares that hash in constant time. There is none when the slot is empty or revoked.
func (d *DB) LiveDuetPortal() (bus.DuetPortal, bool, error) {
	var p bus.DuetPortal
	var created, used, revoked string
	err := d.sql.QueryRowContext(context.Background(),
		`SELECT name, hash, created, last_used, revoked FROM tokens WHERE kind = 'duet-portal' AND revoked = ''`).
		Scan(&p.Name, &p.Hash, &created, &used, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return bus.DuetPortal{}, false, nil
	}
	if err != nil {
		return bus.DuetPortal{}, false, fmt.Errorf("db: live duet portal token: %w", err)
	}
	if p.Created, p.LastUsed, p.Revoked, err = parseTimes(created, used, revoked); err != nil {
		return bus.DuetPortal{}, false, fmt.Errorf("db: live duet portal token: %w", err)
	}
	return p, true, nil
}

// TouchDuetPortal records that the live portal token named name was used at at. It does not wait
// for the write lock: while another writer holds it, it fails at once.
func (d *DB) TouchDuetPortal(name string, at time.Time) error {
	_, err := d.touch.ExecContext(context.Background(),
		`UPDATE tokens SET last_used = ? WHERE name = ? AND kind = 'duet-portal' AND revoked = ''`, fmtTime(at), name)
	if err != nil {
		return fmt.Errorf("db: touch duet portal token: %w", err)
	}
	return nil
}

// RevokeDuet revokes every live Duet credential, which today is the portal token, and returns
// how many. (Task 10's OAuth access and refresh tokens join it when their stores exist.)
func (d *DB) RevokeDuet(at time.Time) (int, error) {
	res, err := d.sql.ExecContext(context.Background(),
		`UPDATE tokens SET revoked = ? WHERE kind = 'duet-portal' AND revoked = ''`, fmtTime(at))
	if err != nil {
		return 0, fmt.Errorf("db: revoke duet: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("db: revoke duet: %w", err)
	}
	return int(n), nil
}
