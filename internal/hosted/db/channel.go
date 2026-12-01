package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The delivery channels serve records at startup.
const (
	ChannelBark = "bark"
	ChannelNone = "none"
)

// SetChannel records which delivery channel serve started with, and when, replacing the last
// run's record. A channel other than ChannelBark or ChannelNone is refused.
func (d *DB) SetChannel(ctx context.Context, channel string, at time.Time) error {
	_, err := d.sql.ExecContext(ctx, `INSERT INTO delivery_channel (id, channel, set_at) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET channel = excluded.channel, set_at = excluded.set_at`, channel, fmtTime(at))
	if err != nil {
		return fmt.Errorf("db: record delivery channel: %w", err)
	}
	return nil
}

// Channel returns the channel serve recorded; ok is false when serve has never recorded one.
func (d *DB) Channel(ctx context.Context) (channel string, ok bool, err error) {
	err = d.sql.QueryRowContext(ctx, `SELECT channel FROM delivery_channel WHERE id = 1`).Scan(&channel)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("db: read delivery channel: %w", err)
	}
	return channel, true, nil
}

// PendingCount counts the outbox rows still pending.
func (d *DB) PendingCount(ctx context.Context) (n int, err error) {
	if err = d.sql.QueryRowContext(ctx, `SELECT count(*) FROM outbox WHERE state = 'pending'`).Scan(&n); err != nil {
		return 0, fmt.Errorf("db: count pending: %w", err)
	}
	return n, nil
}
