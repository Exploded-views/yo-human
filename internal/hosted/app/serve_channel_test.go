package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// recordedChannel reads the channel serve left in the database at path.
func recordedChannel(t *testing.T, path string) (string, bool) {
	t.Helper()
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	ch, ok, err := d.Channel(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ch, ok
}

var allBark = []string{"YH_BARK_URL", "https://bark.example.com", "YH_BARK_USER", "BARK-USER-FAKE", "YH_BARK_PASSWORD", "BARK-PASS-FAKE", "YH_BARK_DEVICE_KEY", "DEVICE-KEY-FAKE"}

func TestServeRecordsItsDeliveryChannelForCheck(t *testing.T) {
	for _, c := range []struct {
		name string
		kv   []string
		want string
	}{{"no bark", nil, db.ChannelNone}, {"all four", allBark, db.ChannelBark}} {
		replaceServe(t, nil)
		env := serveEnv(t, c.kv...)
		if code, _, errs := runApp(env, "serve"); code != ExitOK {
			t.Fatalf("%s: serve exited %d: %s", c.name, code, errs)
		}
		if got, ok := recordedChannel(t, env["YH_DB_PATH"]); !ok || got != c.want {
			t.Errorf("%s: recorded %q (%v), want %q", c.name, got, ok, c.want)
		}
	}
}

// A restart with a different channel replaces what the last run recorded.
func TestServeReplacesTheRecordedChannelOnRestart(t *testing.T) {
	replaceServe(t, nil)
	env := serveEnv(t, allBark...)
	runApp(env, "serve")
	delete(env, "YH_BARK_URL")
	delete(env, "YH_BARK_USER")
	delete(env, "YH_BARK_PASSWORD")
	delete(env, "YH_BARK_DEVICE_KEY")
	runApp(env, "serve")
	if got, ok := recordedChannel(t, env["YH_DB_PATH"]); !ok || got != db.ChannelNone {
		t.Errorf("recorded %q (%v), want none after a restart without Bark", got, ok)
	}
}

// A refused configuration never reaches the database.
func TestServeRecordsNothingWhenItRefusesAHalfSetBark(t *testing.T) {
	replaceServe(t, nil)
	env := serveEnv(t, "YH_BARK_URL", "https://bark.example.com")
	if code, _, _ := runApp(env, "serve"); code != ExitConfig {
		t.Fatalf("serve exited %d, want the config exit", code)
	}
	if got, ok := recordedChannel(t, env["YH_DB_PATH"]); ok {
		t.Errorf("recorded %q after a refused configuration", got)
	}
}

func TestServeFailsWhenItCannotRecordItsChannel(t *testing.T) {
	f := replaceServe(t, nil)
	env := serveEnv(t)
	if _, ok := recordedChannel(t, env["YH_DB_PATH"]); ok { // creates the database
		t.Fatal("a fresh database has a channel")
	}
	dropTable(t, env["YH_DB_PATH"], "delivery_channel")
	code, _, errs := runApp(env, "serve")
	if code != ExitStore || f.calls != 0 || !strings.Contains(errs, "channel") {
		t.Errorf("code=%d calls=%d err=%q, want exit 74 before the listeners start", code, f.calls, errs)
	}
}
