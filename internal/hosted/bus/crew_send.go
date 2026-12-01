package bus

import (
	"context"
	"errors"
	"regexp"
)

var errNotImplemented = errors.New("not implemented")

var prefixRE = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$`)

// ValidPrefix reports whether s may be a session's id prefix: a lowercase letter, then lowercase
// letters, digits and hyphens, ending in a letter or digit, at most 32 characters. An id is the
// prefix, a hyphen and a counter, so a prefix never ends in a hyphen.
func ValidPrefix(s string) bool { return prefixRE.MatchString(s) }

// Send stores a crew message for the node's crew.
func (b *Bus) Send(context.Context, Principal, CrewMessage) (SendResult, error) {
	return SendResult{}, errNotImplemented
}
