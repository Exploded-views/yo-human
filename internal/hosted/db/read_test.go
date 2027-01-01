package db_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// truncateWAL checkpoints the database at path and fails the test unless the checkpoint was not
// held up and left the wal file empty.
func truncateWAL(t *testing.T, path string) {
	t.Helper()
	busy, left := checkpointWAL(t, path)
	if busy != 0 {
		t.Errorf("wal_checkpoint: busy = %d, want 0: a transaction is still open", busy)
	}
	if left != 0 {
		t.Errorf("the wal file has %d bytes after the checkpoint, want 0", left)
	}
}

// checkpointWAL checkpoints the database at path on a connection of its own, which waits for
// nobody. The checkpoint went through when busy and left, the bytes still in the wal file, are 0.
func checkpointWAL(t *testing.T, path string) (busy int, left int64) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var frames, moved int
	if err := raw.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &moved); err != nil {
		t.Fatalf("wal_checkpoint: %v", err)
	}
	return busy, walSize(t, path)
}

func walSize(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

// readThatEnds runs a read that selects and then ends by end. It returns the read's error, or the
// error end panicked with.
func readThatEnds(ctx context.Context, d *db.DB, end func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err, _ = p.(error)
		}
	}()
	return d.Read(ctx, func(x bus.Reader) error {
		if _, _, err := x.ItemByID("itm_none"); err != nil {
			return err
		}
		return end()
	})
}

func TestReadEndsItsTransactionOnAnErrorAndAPanic(t *testing.T) {
	d, path := openTemp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	errRead := errors.New("the read failed")
	for _, c := range []struct {
		id  string
		end func() error
	}{
		{"itm_error", func() error { return errRead }},
		{"itm_panic", func() error { panic(errRead) }},
	} {
		if err := readThatEnds(ctx, d, c.end); !errors.Is(err, errRead) {
			t.Errorf("%s: err = %v, want the function's own", c.id, err)
		}
		insertItem(t, d, item(c.id, "crew", c.id))
		truncateWAL(t, path)
	}
}

// The rollback of a read whose context ended may run in a goroutine of its own, so the checkpoint
// is tried until it goes through.
func TestReadEndsItsTransactionWhenItsContextEnds(t *testing.T) {
	d, path := openTemp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := d.Read(ctx, func(x bus.Reader) error {
		if _, _, err := x.ItemByID("itm_none"); err != nil {
			return err
		}
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	insertItem(t, d, item("itm_1", "crew", "h1"))
	busy, left := checkpointWAL(t, path)
	for end := time.Now().Add(5 * time.Second); (busy != 0 || left != 0) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
		busy, left = checkpointWAL(t, path)
	}
	if busy != 0 || left != 0 {
		t.Errorf("wal_checkpoint: busy = %d with %d bytes left, want 0 and 0: the read is still open", busy, left)
	}
}

// A context that has ended fails both calls at the begin. Only Tx marks the watch for it: a read
// waits for no write lock.
func TestAReadLeavesTheLockWatchAlone(t *testing.T) {
	d, _ := openTemp(t)
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	ctx, watch := bus.WatchLock(ended)
	err := d.Read(ctx, func(bus.Reader) error {
		t.Error("Read ran its function on an ended context")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Read: err = %v, want context.Canceled", err)
	}
	if watch.Waiting() {
		t.Error("Read marked the lock watch")
	}

	ctx, watch = bus.WatchLock(ended)
	err = d.Tx(ctx, func(bus.Tx) error {
		t.Error("Tx ran its function on an ended context")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Tx: err = %v, want context.Canceled", err)
	}
	if !watch.Waiting() {
		t.Error("Tx did not leave the lock watch marked")
	}
}

func TestDeliveryDoesNotWaitForTheWriteLock(t *testing.T) {
	d, _ := openTemp(t)
	holdWriteLock(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ds, err := d.Delivery(ctx, t0)
	if err != nil || ds != nil {
		t.Errorf("Delivery = %v, %v, want nil, nil", ds, err)
	}
}

func hasItem(t *testing.T, x bus.Reader, id string) bool {
	t.Helper()
	_, found, err := x.ItemByID(id)
	if err != nil {
		t.Errorf("ItemByID: %v", err)
	}
	return found
}

func TestReadKeepsOneState(t *testing.T) {
	d, _ := openTemp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := d.Read(ctx, func(x bus.Reader) error {
		if hasItem(t, x, "itm_1") {
			t.Error("the item is there before it was stored")
		}
		if err := d.Tx(ctx, func(w bus.Tx) error { return w.InsertItem(item("itm_1", "crew", "h1")) }); err != nil {
			return err
		}
		if hasItem(t, x, "itm_1") {
			t.Error("an open read saw a commit made after its first select")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if err := d.Read(ctx, func(x bus.Reader) error {
		if !hasItem(t, x, "itm_1") {
			t.Error("the next read does not see the commit")
		}
		return nil
	}); err != nil {
		t.Fatalf("Read: %v", err)
	}
}

// signalStore says when each read transaction has ended.
type signalStore struct {
	*db.DB
	ended chan struct{}
}

func (s signalStore) Read(ctx context.Context, fn func(bus.Reader) error) error {
	err := s.DB.Read(ctx, fn)
	select {
	case s.ended <- struct{}{}:
	default:
	}
	return err
}

// waitReads waits until n reads have ended.
func (s signalStore) waitReads(t *testing.T, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-s.ended:
		case <-time.After(5 * time.Second):
			t.Fatalf("%d reads ended, want %d", i, n)
		}
	}
}

func registerPair(t *testing.T, d *db.DB) {
	t.Helper()
	for _, r := range []bus.Registered{
		{Session: "a", Crew: "crew", Prefix: "aa", Role: bus.RoleLead},
		{Session: "b", Crew: "crew", Prefix: "bb", Role: bus.RoleMember},
	} {
		if err := d.SetRegistry(r); err != nil {
			t.Fatalf("SetRegistry: %v", err)
		}
	}
}

// A call that waits holds no transaction, so the wal file can still be emptied while it waits.
func TestAWaitingCallLetsTheWalShrink(t *testing.T) {
	d, path := openTemp(t)
	registerPair(t, d)
	s := signalStore{d, make(chan struct{}, 8)}
	b := bus.New(s, time.Now, bus.Limits{})
	p := bus.Principal{Kind: bus.PrincipalNode, Name: "tok", Swarm: "crew"}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	m := bus.CrewMessage{Writer: "a", ID: "aa-1", Rev: 1, Kind: bus.MsgInfo, To: "b", Scope: "repo#1", Needs: "none", Body: "fyi"}
	if _, err := b.Send(ctx, p, m); err != nil {
		t.Fatalf("Send: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := b.CrewInbox(ctx, p, bus.InboxQuery{Reader: "a", Wait: 20 * time.Second})
		done <- err
	}()
	s.waitReads(t, 2) // the reader is opened, then its inbox read: nothing there, so the call waits
	if walSize(t, path) == 0 {
		t.Fatal("the wal file is empty before the checkpoint: the test would prove nothing")
	}
	truncateWAL(t, path)
	select {
	case err := <-done:
		t.Fatalf("the call did not wait: %v", err)
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled call did not return")
	}
}
