package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// openRealStore makes the data directory and opens a real database in it.
func openRealStore(t *testing.T) *db.DB {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(dir, "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// registerCrew registers the crew's lead and member sessions.
func registerCrew(t *testing.T, d *db.DB) {
	t.Helper()
	for _, r := range []bus.Registered{
		{Session: "a", Crew: "crew", Prefix: "aa", Role: bus.RoleLead},
		{Session: "b", Crew: "crew", Prefix: "bb", Role: bus.RoleMember},
	} {
		if err := d.SetRegistry(r); err != nil {
			t.Fatal(err)
		}
	}
}

// sendOverdueTask sends the one overdue task from a to b.
func sendOverdueTask(t *testing.T, b *bus.Bus, tok bus.Principal) {
	t.Helper()
	overdue := now().Add(-time.Hour)
	_, err := b.Send(context.Background(), tok, bus.CrewMessage{Writer: "a", ID: "aa-1", Rev: 1, Kind: bus.MsgTask, To: "b",
		Scope: "repo#1", Needs: "none", Due: overdue, Eta: now().Add(time.Hour), Body: "do the thing"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
}

// watcherInbox returns the messages the watcher wrote into b's inbox.
func watcherInbox(t *testing.T, b *bus.Bus, tok bus.Principal) []bus.CrewMessage {
	t.Helper()
	res, err := b.CrewInbox(context.Background(), tok, bus.InboxQuery{Reader: "b", Since: new(int64)})
	if err != nil {
		t.Fatalf("CrewInbox: %v", err)
	}
	var out []bus.CrewMessage
	for _, m := range res.Messages {
		if m.Writer == "watcher" {
			out = append(out, m)
		}
	}
	return out
}

// TestDueWatcherSweepsARealStoreOnItsTick runs the watcher on a fake clock over a real database
// that holds one overdue task: no nudge before the first tick, one to the task's addressee after.
func TestDueWatcherSweepsARealStoreOnItsTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := openRealStore(t)
		defer func() { _ = d.Close() }()
		registerCrew(t, d)
		b := bus.New(d, now, bus.Limits{})
		tok := bus.Principal{Kind: bus.PrincipalNode, Name: "tok-crew", Swarm: "crew"}
		sendOverdueTask(t, b, tok)
		watcherIn := func() []bus.CrewMessage { return watcherInbox(t, b, tok) }

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		a := admin{name: "serve", stderr: &syncBuffer{}, env: noEnv}
		wait := a.startDueWatcher(ctx, Config{DueNudge: true, DueNudgeGrace: time.Minute}, b, &syncBuffer{})

		time.Sleep(dueTick - time.Second)
		synctest.Wait()
		if got := watcherIn(); len(got) != 0 {
			t.Fatalf("before the first tick b's inbox holds %+v, want no nudge", got)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		got := watcherIn()
		if len(got) != 1 || got[0].To != "b" || got[0].Re != "aa-1@1" {
			t.Fatalf("after the first tick b's watcher messages = %+v, want exactly one nudge to b about aa-1@1", got)
		}
		cancel()
		wait()
	})
}
