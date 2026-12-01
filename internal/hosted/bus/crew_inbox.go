package bus

import (
	"context"
	"slices"
	"time"
)

// CrewInbox reads a session's direct lane: the messages addressed to the reader, and the replies
// in threads the reader wrote (messages naming one of its roots in re), never the reader's own,
// after the cursor, oldest first, at most MaxInbox. The cursor is Since when it is set, else the
// reader's stored cursor. Reading moves nothing: only Ack moves the stored cursor, to the seq
// given (never lower, never past the crew's newest). A read looks at no more than MaxInboxScan of
// the crew's messages, those it skips included, and a capped scan ends the call at once, wait or no
// wait. Resume is how far the read got (the last seq returned, or the last it looked at, or the
// cursor): pass it as Since to carry on. Next is the safe point to ack: Resume, so acking it never
// skips a message addressed to the reader; with kinds or scope set it is the cursor the read
// started from instead, since the filter hid messages the reader has not seen, and a filtered read
// gets past a capped window by Resume. With Wait above zero (capped at MaxWait) and nothing new,
// it blocks until a commit in the crew or the wait ends, as Answers does. The reader must be registered in the
// caller's crew. A message of another crew is never returned, by any path.
func (b *Bus) CrewInbox(ctx context.Context, p Principal, q InboxQuery) (InboxResult, error) {
	if e := b.crewNode(p, "read your crew's inbox"); e != nil {
		return InboxResult{}, e
	}
	if e := checkInbox(q); e != nil {
		return InboxResult{}, e
	}
	res, err := b.crewInbox(ctx, p.Swarm, q)
	if cerr := ctx.Err(); err != nil && cerr != nil { // a caller that has gone away gets its context's error
		return InboxResult{}, cerr
	}
	return res, mapStoreErr(err)
}

// checkInbox is every check on a query that needs nothing from the store.
func checkInbox(q InboxQuery) *Error {
	switch {
	case q.Since != nil && *q.Since < 0:
		return invalid("since", "0, or the next of a previous result")
	case q.Ack != nil && *q.Ack < 0:
		return invalid("ack", "a seq you have read: 0, or the next of a previous result")
	case slices.ContainsFunc(q.Kinds, func(k MsgKind) bool { return !slices.Contains(longKinds, k) && !slices.Contains(shortKinds, k) }):
		return invalid("kinds", "task, ask, answer, info, ack, done, nack, revoke or blocked")
	case q.Scope != "" && !crewScopeRE.MatchString(q.Scope):
		return invalid("scope", "a node, or repo#N or repo@sha, at most 128 characters")
	}
	return nil
}

func (b *Bus) crewInbox(ctx context.Context, crew string, q InboxQuery) (InboxResult, error) {
	after, err := b.openReader(ctx, crew, q)
	if err != nil {
		return InboxResult{}, err
	}
	r := InboxRead{Crew: crew, Reader: q.Reader, After: after, Kinds: q.Kinds, Scope: q.Scope, Limit: MaxInbox, Scan: b.scan}
	return b.waitInbox(ctx, r, min(max(q.Wait, 0), MaxWait))
}

// openReader checks the reader, applies the ack and returns the seq to read after.
func (b *Bus) openReader(ctx context.Context, crew string, q InboxQuery) (after int64, err error) {
	err = b.s.Tx(ctx, func(x Tx) error {
		if _, err := member(x, crew, q.Reader, "reader"); err != nil {
			return err
		}
		cursor, err := x.CrewCursor(crew, q.Reader, LaneDirect)
		if err != nil {
			return err
		}
		if q.Ack != nil {
			if cursor, err = ackCursor(x, crew, q.Reader, cursor, *q.Ack); err != nil {
				return err
			}
		}
		after = cursor
		if q.Since != nil {
			after = *q.Since
		}
		return nil
	})
	return after, err
}

// ackCursor raises the stored cursor to ack, which may not be past the crew's newest message: a
// mistaken ack must not blackhole what is yet to come.
func ackCursor(x Tx, crew, reader string, cursor, ack int64) (int64, error) {
	last, err := x.CrewLastSeq(crew)
	if err != nil {
		return 0, err
	}
	if ack > last {
		return 0, invalid("ack", "a seq you have read, not past the newest in your crew")
	}
	return max(cursor, ack), x.CrewSetCursor(crew, reader, LaneDirect, ack)
}

// waitInbox reads, and with a wait and nothing new, sleeps until the crew's next commit or the
// timeout. It subscribes before it reads, so a commit between the read and the wait still wakes it.
func (b *Bus) waitInbox(ctx context.Context, r InboxRead, wait time.Duration) (InboxResult, error) {
	var fired <-chan time.Time
	stop := func() {}
	defer func() { stop() }()
	start := r.After
	filtered := len(r.Kinds) > 0 || r.Scope != ""
	next := func(through int64) int64 {
		if filtered {
			return start // not an ack point: the filter hid messages the reader has not seen
		}
		return through
	}
	for {
		wake := b.wakes.subscribe(r.Crew)
		page, err := b.readInbox(ctx, r)
		if err != nil {
			return InboxResult{}, err
		}
		r.After = page.Through
		// The cap ends the call, as answers does: one call looks at no more than the cap, so a long
		// history is never walked in one transaction chain; Resume says where to carry on.
		if len(page.Messages) > 0 || wait == 0 || page.Capped {
			return InboxResult{Messages: page.Messages, Next: next(page.Through), Resume: page.Through}, nil
		}
		if fired == nil {
			fired, stop = b.timer(wait)
		}
		select {
		case <-wake:
		case <-fired:
			return InboxResult{Messages: []CrewMessage{}, Next: next(r.After), Resume: r.After}, nil
		case <-ctx.Done():
			return InboxResult{}, ctx.Err()
		}
	}
}

func (b *Bus) readInbox(ctx context.Context, r InboxRead) (page InboxPage, err error) {
	err = b.s.Tx(ctx, func(x Tx) (err error) {
		page, err = x.CrewInbox(r)
		return err
	})
	return page, err
}
