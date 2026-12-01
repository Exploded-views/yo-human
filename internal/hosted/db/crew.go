package db

import (
	"errors"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

var errNotImplemented = errors.New("db: not implemented")

// ErrPrefixTaken is what SetRegistry returns for a prefix another session owns.
var ErrPrefixTaken = errors.New("db: that prefix belongs to another session")

// ErrSessionFixed is what SetRegistry returns for a session already registered under another
// crew or prefix.
var ErrSessionFixed = errors.New("db: that session is already registered under another crew or prefix")

// SetRegistry registers a session, or changes its role.
func (d *DB) SetRegistry(bus.Registered) error { return errNotImplemented }

// ListRegistry returns every registered session.
func (d *DB) ListRegistry() ([]bus.Registered, error) { return nil, errNotImplemented }

func (x *txn) Registered(string) (bus.Registered, bool, error) {
	return bus.Registered{}, false, errNotImplemented
}

func (x *txn) CrewInsert(bus.CrewMessage) (int64, error) { return 0, errNotImplemented }

func (x *txn) CrewLatest(string, string) (bus.CrewMessage, bool, error) {
	return bus.CrewMessage{}, false, errNotImplemented
}

func (x *txn) CrewAt(string, string, int) (bus.CrewMessage, bool, error) {
	return bus.CrewMessage{}, false, errNotImplemented
}

func (x *txn) CrewLatestShort(string, string, bus.MsgKind, string) (bus.CrewMessage, bool, error) {
	return bus.CrewMessage{}, false, errNotImplemented
}

func (x *txn) CrewSetState(string, string, int, bus.RootState) error { return errNotImplemented }

func (x *txn) CrewInbox(bus.InboxRead) ([]bus.CrewMessage, error) { return nil, errNotImplemented }

func (x *txn) CrewReplies(string, string, int) ([]bus.CrewMessage, error) {
	return nil, errNotImplemented
}

func (x *txn) CrewByScope(string, string, int) ([]bus.CrewMessage, error) {
	return nil, errNotImplemented
}

func (x *txn) CrewLastSeq(string) (int64, error) { return 0, errNotImplemented }

func (x *txn) CrewCursor(string, string, string) (int64, error) { return 0, errNotImplemented }

func (x *txn) CrewSetCursor(string, string, string, int64) error { return errNotImplemented }
