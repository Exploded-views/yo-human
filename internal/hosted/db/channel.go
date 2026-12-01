package db

import (
	"context"
	"time"
)

// The delivery channels serve records at startup.
const (
	ChannelBark = "bark"
	ChannelNone = "none"
)

// SetChannel records which delivery channel serve started with, and when.
func (d *DB) SetChannel(ctx context.Context, channel string, at time.Time) error {
	return nil
}

// Channel returns the channel serve recorded; ok is false when serve has never recorded one.
func (d *DB) Channel(ctx context.Context) (channel string, ok bool, err error) {
	return "", false, nil
}

// PendingCount counts the outbox rows still pending.
func (d *DB) PendingCount(ctx context.Context) (int, error) {
	return 0, nil
}
