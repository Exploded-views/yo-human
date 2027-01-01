package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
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

// oldToken is a stored token whose last-used time is old: who it names and when it was last used.
type oldToken struct {
	name, token string
	want        bus.Principal
	used        func() (time.Time, error)
}

func openTouchDB(t *testing.T) *db.DB {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(dir, "bus.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func mintedToken(t *testing.T, prefix string) (token, hash string) {
	t.Helper()
	token, hash, err := auth.Mint(prefix)
	if err != nil {
		t.Fatal(err)
	}
	return token, hash
}

func oldNodeToken(t *testing.T, d *db.DB, old time.Time) oldToken {
	t.Helper()
	token, hash := mintedToken(t, auth.PrefixNode)
	if err := d.InsertNode("n1", "crew", "yhn_abcd", hash, old); err != nil {
		t.Fatalf("InsertNode: %v", err)
	}
	if err := d.TouchNode("n1", old); err != nil {
		t.Fatalf("TouchNode: %v", err)
	}
	return oldToken{"node", token, bus.Principal{Kind: bus.PrincipalNode, Name: "n1", Swarm: "crew"}, func() (time.Time, error) {
		n, _, err := d.NodeByHash(hash)
		return n.LastUsed, err
	}}
}

func oldPortalToken(t *testing.T, d *db.DB, old time.Time) oldToken {
	t.Helper()
	token, hash := mintedToken(t, auth.PrefixDuetPortal)
	if _, err := d.InsertDuetPortal("portal", "yhq_abcd", hash, old, false); err != nil {
		t.Fatalf("InsertDuetPortal: %v", err)
	}
	if err := d.TouchDuetPortal("portal", old); err != nil {
		t.Fatalf("TouchDuetPortal: %v", err)
	}
	return oldToken{"portal", token, bus.Principal{Kind: bus.PrincipalDuet, Name: "duet"}, func() (time.Time, error) {
		p, _, err := d.LiveDuetPortal()
		return p.LastUsed, err
	}}
}

// wantVerified verifies the token, which must name its principal, and then holds the stored
// last-used time to wantUsed.
func (c oldToken) wantVerified(t *testing.T, v *auth.Verifier, wantUsed time.Time) {
	t.Helper()
	p, _, err := v.Verify(context.Background(), c.token)
	if err != nil || p != c.want {
		t.Fatalf("%s: Verify = %+v, %v, want %+v", c.name, p, err, c.want)
	}
	used, err := c.used()
	if err != nil {
		t.Fatalf("%s: read the last-used time: %v", c.name, err)
	}
	if !used.Equal(wantUsed) {
		t.Errorf("%s: last used = %v, want %v", c.name, used, wantUsed)
	}
}

func TestACallWithAnOldTokenTimeDoesNotWaitForTheWriteLock(t *testing.T) {
	d := openTouchDB(t)
	old := time.Date(2026, 10, 28, 9, 30, 0, 0, time.UTC)
	at := old.Add(time.Hour)
	tokens := []oldToken{oldNodeToken(t, d, old), oldPortalToken(t, d, old)}
	v := auth.NewVerifier(d, func() time.Time { return at }, time.Minute)
	release := holdWriteLock(t, d)
	for _, c := range tokens {
		start := time.Now()
		c.wantVerified(t, v, old)
		if took := time.Since(start); took >= time.Second {
			t.Errorf("%s: Verify returned after %v, want under 1s", c.name, took)
		}
	}
	release()
	for _, c := range tokens {
		c.wantVerified(t, v, at)
	}
}
