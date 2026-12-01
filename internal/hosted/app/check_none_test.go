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
	_ "modernc.org/sqlite" // the driver, to damage a database file the way a failing disk would
)

// queuePage inserts one pending page row created and due age ago.
func (a adminEnv) queuePage(age time.Duration) {
	a.t.Helper()
	d, err := db.Open(a.path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	at := time.Now().UTC().Add(-age)
	err = d.Tx(context.Background(), func(x bus.Tx) error {
		_, err := x.InsertOutbox(bus.OutboxRow{Kind: bus.OutboxPage, Swarm: "crew", Level: "active", Title: "t", Body: "b", State: bus.OutboxPending, NextAt: at, Created: at})
		return err
	})
	if err != nil {
		a.t.Fatal(err)
	}
}

// With no Bark there is no worker, so a queued page is never drained: that is the bus working as
// designed, not a stuck delivery.
func TestCheckWithNoBarkNamesTheQueuedRowsAndExitsZero(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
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

func TestCheckWithNoBarkAndNothingQueuedSaysSoExplicitly(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	code, out, errs := a.run("check")
	if code != ExitOK || errs != "" || !strings.Contains(out, "delivery: none configured (0 queued)\n") {
		t.Errorf("code=%d out=%q err=%q, want exit 0 and %q", code, out, errs, "delivery: none configured (0 queued)")
	}
}

// Characterization: with Bark fully set, the worker exists, so an overdue row is stuck as before.
func TestCheckWithAllFourBarkVariablesStillCallsAnOverdueRowStuck(t *testing.T) {
	a := newAdmin(t).withBark()
	a.seedDB()
	a.queuePage(time.Hour)
	code, out, _ := a.run("check")
	if code != ExitDegraded || !strings.Contains(out, "delivery: stuck\n") || strings.Contains(out, "none configured") {
		t.Errorf("code=%d out=%q, want delivery: stuck and exit 1", code, out)
	}
}

// Characterization: with Bark fully set and nothing wrong, check prints no delivery line.
func TestCheckWithAllFourBarkVariablesAndHealthyDeliveryPrintsNoDeliveryLine(t *testing.T) {
	a := newAdmin(t).withBark()
	a.seedDB()
	code, out, _ := a.run("check")
	if code != ExitOK || strings.Contains(out, "delivery") {
		t.Errorf("code=%d out=%q, want exit 0 and no delivery line", code, out)
	}
}

// An outbox that cannot be read is a store failure, not "0 queued".
func TestCheckWithNoBarkReportsAnUnreadableOutboxAsAStoreFailure(t *testing.T) {
	a := newAdmin(t)
	a.seedDB()
	raw, err := sql.Open("sqlite", a.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE outbox`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	code, out, errs := a.run("check")
	if code != ExitStore || strings.Contains(out, "none configured") || errs == "" {
		t.Errorf("code=%d out=%q err=%q, want exit 74 and no none-configured line", code, out, errs)
	}
}

func TestCheckRefusesAHalfConfiguredBarkLikeServe(t *testing.T) {
	full := [][2]string{{"YH_BARK_URL", "https://bark.example.com"}, {"YH_BARK_USER", "BARK-USER-FAKE"}, {"YH_BARK_PASSWORD", "BARK-PASS-FAKE"}, {"YH_BARK_DEVICE_KEY", "DEVICE-KEY-FAKE"}}
	for skip := range full { // each variable missing in turn
		a := newAdmin(t)
		a.seedDB()
		for i, kv := range full {
			if i != skip {
				a = a.withVars(kv[0], kv[1])
			}
		}
		wantBarkRefusal(t, "without "+full[skip][0], a)
	}
	// One variable alone is a partial set too.
	a := newAdmin(t).withVars("YH_BARK_URL", "https://bark.example.com")
	a.seedDB()
	wantBarkRefusal(t, "one variable", a)
}

// wantBarkRefusal checks that check refuses the environment like serve: the config exit, the
// variables named, no value printed, nothing on stdout.
func wantBarkRefusal(t *testing.T, label string, a adminEnv) {
	t.Helper()
	code, out, errs := a.run("check")
	if code != ExitConfig || out != "" || !strings.Contains(errs, "YH_BARK_URL") || !strings.Contains(errs, "YH_BARK_DEVICE_KEY") {
		t.Errorf("%s: code=%d out=%q err=%q, want a config refusal naming the variables", label, code, out, errs)
	}
	for _, leak := range []string{"https://bark", "BARK-USER-FAKE", "BARK-PASS-FAKE", "DEVICE-KEY-FAKE"} {
		if strings.Contains(out+errs, leak) {
			t.Errorf("%s: check printed %q", label, leak)
		}
	}
}

// A failed integrity check still wins: whenever the verdict is printed and is not ok, the exit is
// 74 and no delivery line is printed, with no Bark configured.
func TestCheckWithNoBarkStillFailsOnIntegrityProblems(t *testing.T) {
	a := newAdmin(t)
	for i := 0; i < 60; i++ {
		a.create("token", "create", "--name", fmt.Sprintf("node-%d", i), "--swarm", "crew")
	}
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
