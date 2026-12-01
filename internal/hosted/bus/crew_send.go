package bus

import (
	"context"
	"errors"
)

var errNotImplemented = errors.New("not implemented")

// ValidPrefix reports whether s may be a session's id prefix.
func ValidPrefix(string) bool { return false }

// Send stores a crew message for the node's crew.
func (b *Bus) Send(context.Context, Principal, CrewMessage) (SendResult, error) {
	return SendResult{}, errNotImplemented
}
