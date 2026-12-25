package bus

import (
	"context"
	"slices"
	"time"
)

// CrewInbox reads a session's direct lane: the messages addressed to the reader, and the replies
// in threads the reader wrote (messages naming one of its roots in re, except the due watcher's
// lines to others), never the reader's own, after the cursor, oldest first, at most MaxInbox. The cursor is Since when it is set, else the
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
	var e *Error
	if q.Reader, _, e = b.bindSession(p, q.Reader, "reader"); e != nil {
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

// openReader checks the reader, applies the ack and returns the seq to read after. Only a call
// with an ack writes, so only that one takes the write lock.
func (b *Bus) openReader(ctx context.Context, crew string, q InboxQuery) (after int64, err error) {
	if q.Ack == nil {
		err = b.s.Read(ctx, func(x Reader) error {
			cursor, err := readerCursor(x, crew, q.Reader)
			after = startAfter(cursor, q.Since)
			return err
		})
		return after, err
	}
	err = b.s.Tx(ctx, func(x Tx) error {
		cursor, err := readerCursor(x, crew, q.Reader)
		if err != nil {
			return err
		}
		cursor, err = ackCursor(x, crew, q.Reader, cursor, *q.Ack)
		after = startAfter(cursor, q.Since)
		return err
	})
	return after, err
}

// readerCursor checks that the reader is a session of crew and returns its stored cursor.
func readerCursor(x Reader, crew, reader string) (int64, error) {
	if _, err := member(x, crew, reader, "reader"); err != nil {
		return 0, err
	}
	return x.CrewCursor(crew, reader, LaneDirect)
}

// startAfter is since when the caller set it, else the stored cursor.
func startAfter(cursor int64, since *int64) int64 {
	if since != nil {
		return *since
	}
	return cursor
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
	for {
		wake := b.wakes.subscribe(r.Crew)
		page, err := b.readInbox(ctx, r)
		if err != nil {
			return InboxResult{}, err
		}
		r.After = page.Through
		if endsCall(page, wait) {
			return inboxResultOf(page.Messages, page.Through, start, r), nil
		}
		if fired == nil {
			fired, stop = b.timer(wait)
		}
		select {
		case <-wake:
		case <-fired:
			return inboxResultOf([]CrewMessage{}, r.After, start, r), nil
		case <-ctx.Done():
			return InboxResult{}, ctx.Err()
		}
	}
}

// endsCall says whether a page ends the call: it has messages, or the caller does not wait, or the
// scan cap ended the look. The cap ends the call as it does in answers: one call looks at no more
// than the cap, so a long history is never walked in one chain of transactions, and Resume says
// where to carry on.
func endsCall(page InboxPage, wait time.Duration) bool {
	return len(page.Messages) > 0 || wait == 0 || page.Capped
}

// inboxResultOf is the result of a call that looked through the seq through, having started after
// start. Resume is through. Next, the safe point to ack, is through too, except for a filtered
// read: the filter hid messages the reader has not seen, so it is not an ack point and Next stays
// at start.
func inboxResultOf(msgs []CrewMessage, through, start int64, r InboxRead) InboxResult {
	next := through
	if len(r.Kinds) > 0 || r.Scope != "" {
		next = start
	}
	return InboxResult{Messages: msgs, Next: next, Resume: through}
}

func (b *Bus) readInbox(ctx context.Context, r InboxRead) (page InboxPage, err error) {
	err = b.s.Read(ctx, func(x Reader) (err error) {
		page, err = x.CrewInbox(r)
		return err
	})
	return page, err
}
