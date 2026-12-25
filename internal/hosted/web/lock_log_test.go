package web_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
	"github.com/Exploded-views/yo-human/internal/hosted/web"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The whole text of the two failures a caller can get here.
const (
	deadlineText = `{"v":1,"error":{"code":"internal","what":"the call outlived its deadline","valid":"a retry",` +
		`"fix":"try again; a write may have committed, so read before repeating a post that has no handle"}}`
	internalText = `{"v":1,"error":{"code":"internal","what":"the bus","valid":"a retry",` +
		`"fix":"try again; if it keeps failing, tell the owner"}}`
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

// insideTx begins a real transaction and runs in instead of the caller's function.
type insideTx struct {
	*db.DB
	in func() error
}

func (s insideTx) Tx(ctx context.Context, _ func(bus.Tx) error) error {
	return s.DB.Tx(ctx, func(bus.Tx) error { return s.in() })
}

// failedSend is one way a send fails: the store it runs over, what is done just before it, the
// tool deadline, the text the caller must get, the value the log must give waiting_for_lock and
// what the logged cause must hold, if anything in particular.
type failedSend struct {
	name     string
	wrap     func(*db.DB) bus.Store
	before   func(t *testing.T, h *harness)
	deadline time.Duration
	text     string
	waiting  string
	cause    string
}

const (
	shortDeadline = 300 * time.Millisecond
	// pastLockWait is longer than the store waits for the write lock, so the begin gives up first.
	pastLockWait = 8 * time.Second
)

func lockHeld(t *testing.T, h *harness) { holdWriteLock(t, h.d) }

func plainStore(d *db.DB) bus.Store { return d }

func failsInside(d *db.DB) bus.Store {
	return insideTx{d, func() error { return errors.New("failed inside the transaction") }}
}

// stuckInside is a store whose transaction, once begun, stays until release is closed.
func stuckInside(release chan struct{}) func(*db.DB) bus.Store {
	return func(d *db.DB) bus.Store {
		return insideTx{d, func() error {
			select {
			case <-release:
			case <-time.After(30 * time.Second):
			}
			return errors.New("released")
		}}
	}
}

func failedSends() []failedSend {
	release := make(chan struct{})
	return []failedSend{
		{"stuck on the write lock", plainStore, lockHeld, shortDeadline, deadlineText, "true", ""},
		{"gives up on a busy database", plainStore, lockHeld, pastLockWait, internalText, "true", "database is locked"},
		{"fails after the begin", failsInside, func(*testing.T, *harness) {}, shortDeadline, internalText, "false", ""},
		{"outlives its deadline after the begin", stuckInside(release),
			func(t *testing.T, _ *harness) { t.Cleanup(func() { close(release) }) }, shortDeadline, deadlineText, "false", ""},
		{"the begin fails on a closed database", plainStore, closeDatabase, shortDeadline, internalText, "false", ""},
	}
}

func closeDatabase(t *testing.T, h *harness) {
	t.Helper()
	if err := h.d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func registerSenders(t *testing.T, d *db.DB) {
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

// errorText is the text content of a tool error.
func errorText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if !res.IsError || len(res.Content) != 1 {
		t.Fatalf("result = %+v, want one tool error", res)
	}
	c, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content = %T, want text", res.Content[0])
	}
	return c.Text
}

func TestFailedCallLogsWhetherItWasWaitingForTheLock(t *testing.T) {
	for _, c := range failedSends() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			h := newHarnessOver(t, c.wrap, func(cfg *web.Config) {
				cfg.ToolDeadline = c.deadline
				cfg.Log = slog.New(slog.NewTextHandler(&logs, nil))
			})
			registerSenders(t, h.d)
			cs := h.session(h.node)
			c.before(t, h)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			args := obj{"writer": "a", "id": "aa-1", "rev": 1, "kind": "info", "to": "b", "scope": "repo#1", "needs": "none", "body": "fyi"}
			res, err := cs.CallTool(ctx, callParams("send", args))
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			eq(t, "the text the caller sees", errorText(t, res), c.text)
			if !strings.Contains(logs.String(), "waiting_for_lock="+c.waiting) {
				t.Errorf("log = %q, want waiting_for_lock=%s", logs.String(), c.waiting)
			}
			if !strings.Contains(logs.String(), c.cause) {
				t.Errorf("log = %q, want the cause to hold %q", logs.String(), c.cause)
			}
		})
	}
}
