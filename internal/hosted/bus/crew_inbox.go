package bus

import "context"

// CrewInbox reads a session's direct lane.
func (b *Bus) CrewInbox(context.Context, Principal, InboxQuery) (InboxResult, error) {
	return InboxResult{}, errNotImplemented
}
