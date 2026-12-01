package bus

import "context"

// Threads reads the threads of one root id or of one scope, in the node's crew only.
func (b *Bus) Threads(context.Context, Principal, string, string) ([]CrewThread, error) {
	return nil, errNotImplemented
}
