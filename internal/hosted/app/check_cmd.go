package app

import (
	"context"
	"fmt"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// check is `check [--db PATH]`: SQLite's integrity verdict and the row counts, then the delivery
// state, or, with no Bark channel configured, how many rows are queued.
func (a admin) check(args []string) int {
	fs, path := a.flags()
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	// check reads only the four Bark variables beyond YH_DB_PATH, never the server's full
	// configuration, and refuses a partial set the way serve does.
	ch, err := barkChannel(Config{BarkURL: a.env("YH_BARK_URL"), BarkUser: a.env("YH_BARK_USER"),
		BarkPassword: Secret(a.env("YH_BARK_PASSWORD")), BarkDeviceKey: Secret(a.env("YH_BARK_DEVICE_KEY"))})
	if err != nil {
		a.say("check: %v", err)
		return ExitConfig
	}
	return a.withDB(dbPath(a.env, *path), true, func(d *db.DB) error {
		c, err := d.Check(context.Background())
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(a.stdout, "integrity: %s\nitems: %d\ndecisions: %d\nrelays: %d\nevents: %d\nmessages: %d\ntokens: %d\n",
			c.Integrity, c.Items, c.Decisions, c.Relays, c.Events, c.Messages, c.Tokens)
		if c.Integrity != "ok" {
			return errDamaged
		}
		if ch == nil {
			return a.printNoChannel(d)
		}
		ds, err := d.Delivery(context.Background(), now())
		if err != nil || ds == nil {
			return err
		}
		a.printDelivery(ds)
		return errDegraded
	})
}

// printNoChannel is the delivery line when no Bark channel is configured: serve runs no worker, so
// a queued page is never drained, and that is not a fault. The line says how many rows are queued.
func (a admin) printNoChannel(d *db.DB) error {
	var rows []bus.OutboxRow
	if err := d.Tx(context.Background(), func(x bus.Tx) (err error) { rows, err = x.AllOutbox(); return }); err != nil {
		return err
	}
	queued := 0
	for _, r := range rows {
		if r.State == bus.OutboxPending {
			queued++
		}
	}
	_, _ = fmt.Fprintf(a.stdout, "delivery: none configured (%d queued)\n", queued)
	return nil
}

// printDelivery says why delivery is not healthy, with the same counts Duet's views carry.
func (a admin) printDelivery(ds *bus.DeliveryState) {
	why := "stuck"
	switch {
	case ds.Broken:
		why = "broken"
	case ds.Failed > 0:
		why = "refused"
	}
	_, _ = fmt.Fprintf(a.stdout, "delivery: %s\n", why)
	if ds.Broken {
		_, _ = fmt.Fprintf(a.stdout, "delivery_since: %s\n", ds.Since.UTC().Format(time.RFC3339))
	}
	_, _ = fmt.Fprintf(a.stdout, "delivery_status: %d\ndelivery_failed: %d\ndelivery_pending: %d\n", ds.Status, ds.Failed, ds.Pending)
}
