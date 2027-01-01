package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// brokenStore is a store whose every transaction fails at once, without touching a disk.
type brokenStore struct{ bus.Store }

func (brokenStore) Tx(context.Context, func(bus.Tx) error) error { return errors.New("store down") }

func (brokenStore) Read(context.Context, func(bus.Reader) error) error {
	return errors.New("store down")
}

// TestDueWatcherLogsAFailedSweepAndKeepsGoing runs the watcher on a fake clock (synctest), so the
// real 60 s tick is crossed without waiting: each tick's sweep fails while ctx is live, each is
// logged, and the watcher is still running until ctx ends.
func TestDueWatcherLogsAFailedSweepAndKeepsGoing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		said, logs := &syncBuffer{}, &syncBuffer{}
		a := admin{name: "serve", stderr: said, env: noEnv}
		b := bus.New(brokenStore{}, now, bus.Limits{})
		wait := a.startDueWatcher(ctx, Config{DueNudge: true, DueNudgeGrace: time.Minute}, b, logs)

		const failed = "due watcher: sweep failed"
		time.Sleep(dueTick + time.Second)
		synctest.Wait()
		if n := strings.Count(logs.String(), failed); n != 1 {
			t.Fatalf("after one tick the log holds %d %q lines, want 1: %q", n, failed, logs.String())
		}
		time.Sleep(dueTick)
		synctest.Wait()
		if n := strings.Count(logs.String(), failed); n != 2 {
			t.Fatalf("after two ticks the log holds %d %q lines, want 2 (the watcher must keep going): %q", n, failed, logs.String())
		}
		if strings.Contains(said.String(), dueStopped) {
			t.Fatalf("the watcher stopped on a failed sweep: %q", said.String())
		}
		cancel()
		wait()
		if !strings.Contains(said.String(), dueStopped) {
			t.Errorf("stderr %q lacks %q after ctx ended", said.String(), dueStopped)
		}
		if n := strings.Count(logs.String(), failed); n != 2 {
			t.Errorf("a sweep that failed because ctx ended was logged: %d lines, want 2", n)
		}
	})
}
