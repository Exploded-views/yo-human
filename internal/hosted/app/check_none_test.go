package app

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
	_ "modernc.org/sqlite" // the driver, to drop a table out from under check
)

// queueRow inserts one outbox row of the given state, created and due age ago.
func (a adminEnv) queueRow(state bus.OutboxState, age time.Duration) {
	a.t.Helper()
	d, err := db.Open(a.path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	at := time.Now().UTC().Add(-age)
	row := bus.OutboxRow{Kind: bus.OutboxPage, Swarm: "crew", Level: "active", Title: "t", Body: "b", State: state, NextAt: at, Created: at}
	if state == bus.OutboxFailed {
		row.FailedAt, row.LastStatus = at, 400
	}
	if state == bus.OutboxSent {
		row.SentAt = at
	}
	err = d.Tx(context.Background(), func(x bus.Tx) error { _, err := x.InsertOutbox(row); return err })
	if err != nil {
		a.t.Fatal(err)
	}
}

func (a adminEnv) queuePage(age time.Duration) { a.t.Helper(); a.queueRow(bus.OutboxPending, age) }

// setChannel records the delivery channel the way serve does at startup.
func (a adminEnv) setChannel(channel string) {
	a.t.Helper()
	d, err := db.Open(a.path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.SetChannel(context.Background(), channel, time.Now().UTC()); err != nil {
		a.t.Fatal(err)
	}
}

// dropTable removes a table through a second connection.
func dropTable(t *testing.T, path, table string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec(`DROP TABLE ` + table); err != nil {
		t.Fatal(err)
	}
}

// With no channel there is no worker, so a queued page is never drained: that is the bus working as
// designed, not a stuck delivery.
func TestCheckWithNoChannelNamesTheQueuedRowsAndExitsZero(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	a.setChannel(db.ChannelNone)
	a.queuePage(time.Hour) // far past the overdue window
	code, out, errs := a.run("check")
	if code != ExitOK || errs != "" || !strings.Contains(out, "delivery: none configured (1 queued)\n") || strings.Contains(out, "stuck") {
		t.Errorf("code=%d out=%q err=%q, want exit 0 and %q", code, out, errs, "delivery: none configured (1 queued)")
	}
	a.queuePage(time.Second) // a fresh row is counted too
	if code, out, _ := a.run("check"); code != ExitOK || !strings.Contains(out, "delivery: none configured (2 queued)\n") {
		t.Errorf("two rows: code=%d out=%q", code, out)
	}
}

// Only pending rows are queued: a sent, a failed and a superseded row are not.
func TestCheckWithNoChannelCountsOnlyPendingRows(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	a.setChannel(db.ChannelNone)
	for _, s := range []bus.OutboxState{bus.OutboxSent, bus.OutboxFailed, bus.OutboxSuperseded, bus.OutboxPending} {
		a.queueRow(s, time.Hour)
	}
	if code, out, _ := a.run("check"); code != ExitOK || !strings.Contains(out, "delivery: none configured (1 queued)\n") {
		t.Errorf("code=%d out=%q, want (1 queued)", code, out)
	}
}

func TestCheckWithNoChannelAndNothingQueuedSaysSoExplicitly(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	a.setChannel(db.ChannelNone)
	code, out, errs := a.run("check")
	if code != ExitOK || errs != "" || !strings.Contains(out, "delivery: none configured (0 queued)\n") {
		t.Errorf("code=%d out=%q err=%q, want exit 0 and %q", code, out, errs, "delivery: none configured (0 queued)")
	}
}

// Characterization: with Bark recorded, the worker exists, so an overdue row is stuck as before.
func TestCheckWithBarkRecordedStillCallsAnOverdueRowStuck(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	a.setChannel(db.ChannelBark)
	a.queuePage(time.Hour)
	code, out, _ := a.run("check")
	if code != ExitDegraded || !strings.Contains(out, "delivery: stuck\n") || strings.Contains(out, "none configured") {
		t.Errorf("code=%d out=%q, want delivery: stuck and exit 1", code, out)
	}
}

// With a channel recorded and nothing pending, failed or broken, check says delivery is ok and
// names the recorded channel.
func TestCheckPrintsDeliveryOKWhenHealthy(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	a.setChannel(db.ChannelBark)
	code, out, errs := a.run("check")
	want := fmt.Sprintf("delivery: ok (%s)\n", db.ChannelBark)
	if code != ExitOK || errs != "" || !strings.Contains(out, want) {
		t.Errorf("code=%d out=%q err=%q, want exit 0 and %q", code, out, errs, want)
	}
	for _, bad := range []string{"delivery_status", "stuck", "broken", "refused"} {
		if strings.Contains(out, bad) {
			t.Errorf("out=%q contains %q on a healthy delivery", out, bad)
		}
	}
}

// serve has not recorded its channel: check says so, and does not call a queued row stuck.
func TestCheckWithNoRecordedChannelSaysUnknownAndExitsZero(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	a.queuePage(time.Hour)
	code, out, errs := a.run("check")
	if code != ExitOK || errs != "" || !strings.Contains(out, "delivery: unknown (serve has not recorded its channel)\n") || strings.Contains(out, "stuck") {
		t.Errorf("code=%d out=%q err=%q, want exit 0 and the unknown line", code, out, errs)
	}
}

// check judges delivery from what serve recorded, never from its own environment: a shell with all
// four YH_BARK_* set or only one of them does not change the verdict, and nothing is refused.
func TestCheckIgnoresTheShellsBarkVariables(t *testing.T) {
	for _, env := range []adminEnv{newAdmin(t).withBark(), newAdmin(t).withVars("YH_BARK_URL", "https://bark.example.com")} {
		env.seedDB()
		env.setChannel(db.ChannelNone)
		env.queuePage(time.Hour)
		code, out, errs := env.run("check")
		if code != ExitOK || errs != "" || !strings.Contains(out, "delivery: none configured (1 queued)\n") {
			t.Errorf("code=%d out=%q err=%q, want none configured and exit 0 whatever the shell sets", code, out, errs)
		}
	}
	a := newAdmin(t)
	a.seedDB()
	a.setChannel(db.ChannelBark)
	a.queuePage(time.Hour)
	if code, out, _ := a.run("check"); code != ExitDegraded || !strings.Contains(out, "delivery: stuck\n") {
		t.Errorf("bark recorded, empty shell: code=%d out=%q, want stuck", code, out)
	}
}

// A table that cannot be read is a store failure, never "0 queued" or a healthy delivery.
func TestCheckReportsUnreadableDeliveryTablesAsStoreFailures(t *testing.T) {
	for _, c := range []struct{ name, channel, drop string }{
		{"the outbox with no channel", db.ChannelNone, "outbox"},
		{"the channel row", db.ChannelNone, "delivery_channel"},
		{"the nudge state with bark", db.ChannelBark, "nudge_state"},
	} {
		a := newAdmin(t)
		a.seedDB()
		a.setChannel(c.channel)
		dropTable(t, a.path, c.drop)
		code, out, errs := a.run("check")
		if code != ExitStore || strings.Contains(out, "none configured") || errs == "" {
			t.Errorf("%s: code=%d out=%q err=%q, want exit 74 and no none-configured line", c.name, code, out, errs)
		}
	}
}

// A failed integrity check still wins: whenever the verdict is printed and is not ok, the exit is
// 74 and no delivery line is printed, with no channel recorded.
func TestCheckWithNoChannelStillFailsOnIntegrityProblems(t *testing.T) {
	a := newAdmin(t)
	for i := 0; i < 60; i++ {
		a.create("token", "create", "--name", fmt.Sprintf("node-%d", i), "--swarm", "crew")
	}
	a.setChannel(db.ChannelNone)
	orig, err := os.ReadFile(a.path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := 0
	for page := 1; page < len(orig)/4096; page++ {
		corruptPage(t, a.path, orig, page)
		code, out, _ := a.run("check")
		if !strings.HasPrefix(out, "integrity: ") || strings.HasPrefix(out, "integrity: ok") {
			continue
		}
		damaged++
		if code != ExitStore || strings.Contains(out, "delivery:") {
			t.Fatalf("page %d: code=%d out=%q, want 74 and no delivery line", page+1, code, out)
		}
	}
	if damaged == 0 {
		t.Fatal("no damaged page gave a verdict: the test no longer reaches integrity_check")
	}
}
