package db_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

func TestChannelIsUnrecordedUntilServeSetsIt(t *testing.T) {
	d, _ := openTemp(t)
	ch, ok, err := d.Channel(context.Background())
	if err != nil || ok || ch != "" {
		t.Errorf("Channel = %q, %v, %v, want no row", ch, ok, err)
	}
}

func TestSetChannelRecordsAndReplacesTheOneRow(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	for _, want := range []string{db.ChannelBark, db.ChannelNone, db.ChannelBark} {
		if err := d.SetChannel(ctx, want, t0); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := d.Channel(ctx); err != nil || !ok || got != want {
			t.Errorf("Channel = %q, %v, %v, want %q", got, ok, err, want)
		}
	}
}

func TestSetChannelKeepsOneRowWithTheLatestTime(t *testing.T) {
	d, path := openTemp(t)
	ctx := context.Background()
	if err := d.SetChannel(ctx, db.ChannelBark, t0); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(time.Hour)
	if err := d.SetChannel(ctx, db.ChannelNone, later); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	var n int
	var setAt string
	if err := raw.QueryRow(`SELECT count(*), max(set_at) FROM delivery_channel`).Scan(&n, &setAt); err != nil {
		t.Fatal(err)
	}
	const layout = "2006-01-02T15:04:05.000000000Z"
	if n != 1 || setAt != later.Format(layout) {
		t.Errorf("rows = %d, set_at = %q, want one row set at %s", n, setAt, later.Format(layout))
	}
}

func TestSetChannelRefusesAnUnknownChannel(t *testing.T) {
	d, _ := openTemp(t)
	if err := d.SetChannel(context.Background(), "ntfy", t0); err == nil {
		t.Error("SetChannel accepted a channel that is neither bark nor none")
	}
}

func TestPendingCountCountsOnlyPendingRows(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	if n, err := d.PendingCount(ctx); err != nil || n != 0 {
		t.Fatalf("PendingCount on an empty outbox = %d, %v", n, err)
	}
	tx(t, d, func(x bus.Tx) error {
		for _, s := range []bus.OutboxState{bus.OutboxSent, bus.OutboxFailed, bus.OutboxSuperseded, bus.OutboxPending, bus.OutboxPending} {
			row := bus.OutboxRow{Kind: bus.OutboxPage, Swarm: "s", Level: "active", Title: "t", Body: "b", State: s, NextAt: t0, Created: t0, SentAt: t0, FailedAt: t0}
			if _, err := x.InsertOutbox(row); err != nil {
				return err
			}
		}
		return nil
	})
	if n, err := d.PendingCount(ctx); err != nil || n != 2 {
		t.Errorf("PendingCount = %d, %v, want 2", n, err)
	}
}

func TestChannelMethodsReportQueryFailures(t *testing.T) {
	d, path := openTemp(t)
	rawExec(t, path, "DROP TABLE delivery_channel", "DROP TABLE outbox")
	ctx := context.Background()
	if err := d.SetChannel(ctx, db.ChannelNone, t0); err == nil {
		t.Error("SetChannel without its table: no error")
	}
	if _, _, err := d.Channel(ctx); err == nil {
		t.Error("Channel without its table: no error")
	}
	if _, err := d.PendingCount(ctx); err == nil {
		t.Error("PendingCount without the outbox: no error")
	}
}
