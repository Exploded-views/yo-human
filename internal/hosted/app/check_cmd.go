package app

import (
	"context"
	"fmt"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// check is `check [--db PATH]`: SQLite's integrity verdict and the row counts, then the delivery
// state, always one "delivery:" line ("ok (<channel>)" when the recorded channel is healthy). It
// reads only YH_DB_PATH: which channel delivery runs through is what serve recorded in the database
// at its last start, never the environment of the shell that runs check.
func (a admin) check(args []string) int {
	fs, path := a.flags()
	if code, stop := a.parse(fs, args); stop {
		return code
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
		channel, recorded, err := d.Channel(context.Background())
		switch {
		case err != nil:
			return err
		case !recorded:
			_, _ = fmt.Fprintln(a.stdout, "delivery: unknown (serve has not recorded its channel)")
			return nil
		case channel == db.ChannelNone:
			return a.printNoChannel(d)
		}
		ds, err := d.Delivery(context.Background(), now())
		switch {
		case err != nil:
			return err
		case ds == nil:
			// Healthy: say so, so a healthy bus and a missing line never look the same. The
			// channel is safe to print as is: the schema allows only "bark" and "none"
			// (migration 0007's CHECK), and "none" took the branch above.
			_, _ = fmt.Fprintf(a.stdout, "delivery: ok (%s)\n", channel)
			return nil
		}
		a.printDelivery(ds)
		return errDegraded
	})
}

// printNoChannel is the delivery line when serve started with no Bark channel: it runs no worker,
// so a queued page is never drained, and that is not a fault. The line says how many are queued.
// A broken flag or a refused message left from an earlier run with Bark is not reported while no
// channel is configured.
func (a admin) printNoChannel(d *db.DB) error {
	queued, err := d.PendingCount(context.Background())
	if err != nil {
		return err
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
