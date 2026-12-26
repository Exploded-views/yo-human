package db_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// holdWriteLock opens a write transaction on d and keeps it open until release is called. release
// also runs at cleanup, may be called twice, and returns once the transaction has ended.
func holdWriteLock(t *testing.T, d *db.DB) (release func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	held, let, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var txErr error
	go func() {
		defer close(done)
		txErr = d.Tx(ctx, func(bus.Tx) error {
			close(held)
			select {
			case <-let:
			case <-ctx.Done():
			}
			return nil
		})
	}()
	var once sync.Once
	release = func() {
		once.Do(func() {
			close(let)
			<-done
			cancel()
			if txErr != nil {
				t.Errorf("the transaction that held the write lock: %v", txErr)
			}
		})
	}
	t.Cleanup(release)
	select {
	case <-held:
	case <-done:
		t.Fatalf("the write lock was not taken: %v", txErr)
	}
	return release
}

// touched is one kind of token: how its last-used time is written and read.
type touched struct {
	name  string
	touch func(time.Time) error
	used  func() (time.Time, error)
}

func touchedTokens(t *testing.T, d *db.DB) []touched {
	t.Helper()
	if err := d.InsertNode("n1", "crew", "yhn_abcd", "hash-node", t0); err != nil {
		t.Fatalf("InsertNode: %v", err)
	}
	if _, err := d.InsertDuetPortal("portal", "yhq_abcd", "hash-portal", t0, false); err != nil {
		t.Fatalf("InsertDuetPortal: %v", err)
	}
	return []touched{
		{"node", func(at time.Time) error { return d.TouchNode("n1", at) }, func() (time.Time, error) {
			n, _, err := d.NodeByHash("hash-node")
			return n.LastUsed, err
		}},
		{"portal", func(at time.Time) error { return d.TouchDuetPortal("portal", at) }, func() (time.Time, error) {
			p, _, err := d.LiveDuetPortal()
			return p.LastUsed, err
		}},
	}
}

func wantUsed(t *testing.T, c touched, want time.Time) {
	t.Helper()
	got, err := c.used()
	if err != nil {
		t.Fatalf("%s: read the last-used time: %v", c.name, err)
	}
	if !got.Equal(want) {
		t.Errorf("%s: last used = %v, want %v", c.name, got, want)
	}
}

func wantTouchRefusedAtOnce(t *testing.T, c touched, at time.Time) {
	t.Helper()
	start := time.Now()
	err := c.touch(at)
	if took := time.Since(start); took >= time.Second {
		t.Errorf("%s: the touch returned after %v, want under 1s", c.name, took)
	}
	if err == nil {
		t.Errorf("%s: the touch succeeded while the write lock was held", c.name)
	}
	wantUsed(t, c, time.Time{})
}

func TestCloseEndsTheTouchConnectionToo(t *testing.T) {
	d, _ := openTemp(t)
	tokens := touchedTokens(t, d)
	at := t0.Add(time.Hour)
	if err := d.TouchNode("n1", at); err != nil { // the touches' own connection is now open
		t.Fatalf("TouchNode: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, c := range tokens {
		start := time.Now()
		if err := c.touch(at); err == nil {
			t.Errorf("%s: the touch succeeded on a closed database", c.name)
		}
		if took := time.Since(start); took >= time.Second {
			t.Errorf("%s: the touch returned after %v, want at once", c.name, took)
		}
	}
}

func TestTouchDoesNotWaitForTheWriteLock(t *testing.T) {
	d, _ := openTemp(t)
	tokens := touchedTokens(t, d)
	at := t0.Add(time.Hour)
	release := holdWriteLock(t, d)
	for _, c := range tokens {
		wantTouchRefusedAtOnce(t, c, at)
	}
	release()
	for _, c := range tokens {
		if err := c.touch(at); err != nil {
			t.Fatalf("%s: touch after the release: %v", c.name, err)
		}
		wantUsed(t, c, at)
	}
}
