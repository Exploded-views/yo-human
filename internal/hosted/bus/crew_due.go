package bus

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// watcherName is the author of a due nudge: a reserved name, so no session can claim it.
const watcherName = "watcher"

// MaxDueAge is how far past due plus grace a line may be and still be nudged: older lines are
// left alone, so switching the watcher on does not flood inboxes with old lines. It is fixed.
const MaxDueAge = 24 * time.Hour

// DueSweep nudges the sessions waiting on a task or ask whose due passed, once per rev and
// recipient. A root counts when its due plus grace is before at, it is still open, and its
// addressee has sent nothing naming its current rev. An answer another session relayed for the
// addressee with a session token is not the addressee's. The nudges go to the addressee and the
// crew's leads, and, when the addressee is itself a lead, to the root's author (by). All that one
// sweep stores is one transaction; each nudge is an info line written by "watcher". It returns the
// nudges stored, oldest first.
//
// A first look, in a read transaction, asks whether any line owes a nudge that is not recorded, and
// the sweep ends there when none does. That look only saves the write lock: the transaction looks at
// everything again under the lock and alone decides what is stored.
func (b *Bus) DueSweep(ctx context.Context, at time.Time, grace time.Duration) ([]CrewMessage, error) {
	owed, err := b.anyNudgeOwed(ctx, at, grace)
	if err != nil {
		return nil, mapStoreErr(err)
	}
	if !owed {
		return nil, nil
	}
	var sent []CrewMessage
	err = b.s.Tx(ctx, func(x Tx) error {
		sent = nil // a retried transaction starts over
		roots, err := dueRoots(x, at, grace)
		if err != nil {
			return err
		}
		for _, root := range roots {
			nudges, err := nudgeRoot(x, root, at)
			if err != nil {
				return err
			}
			sent = append(sent, nudges...)
		}
		return nil
	})
	if err != nil {
		return nil, mapStoreErr(err)
	}
	woken := map[string]bool{}
	for _, m := range sent {
		if !woken[m.Crew] {
			woken[m.Crew] = true
			b.committed(m.Crew)
		}
	}
	return sent, nil
}

// dueRoots lists the roots a sweep at at looks at.
func dueRoots(x Reader, at time.Time, grace time.Duration) ([]CrewMessage, error) {
	return x.CrewOverdue(at.Add(-grace), at.Add(-grace-MaxDueAge))
}

// anyNudgeOwed reports, without the write lock, whether a sweep at at has a nudge to store.
func (b *Bus) anyNudgeOwed(ctx context.Context, at time.Time, grace time.Duration) (bool, error) {
	var owed bool
	err := b.s.Read(ctx, func(x Reader) error {
		owed = false // a retried transaction starts over
		roots, err := dueRoots(x, at, grace)
		if err != nil {
			return err
		}
		for _, root := range roots {
			if owed, err = rootOwesNudge(x, root); err != nil || owed {
				return err
			}
		}
		return nil
	})
	return owed, err
}

// rootOwesNudge reports whether one of root's recipients has no nudge recorded.
func rootOwesNudge(x Reader, root CrewMessage) (bool, error) {
	to, err := nudgeRecipients(x, root)
	if err != nil {
		return false, err
	}
	for _, r := range to {
		nudged, err := x.CrewDueNudged(root.Crew, root.ID, root.Rev, r)
		if err != nil {
			return false, err
		}
		if !nudged {
			return true, nil
		}
	}
	return false, nil
}

// nudgeRoot stores the nudges one overdue root is owed and returns them.
func nudgeRoot(x Tx, root CrewMessage, at time.Time) ([]CrewMessage, error) {
	to, err := nudgeRecipients(x, root)
	if err != nil {
		return nil, err
	}
	var out []CrewMessage
	seen := map[string]bool{}
	for _, r := range to {
		if seen[r] {
			continue
		}
		seen[r] = true
		m, fresh, err := nudgeOne(x, root, r, at)
		if err != nil {
			return nil, err
		}
		if fresh {
			out = append(out, m)
		}
	}
	return out, nil
}

// nudgeRecipients lists who an overdue root owes a nudge, in order: none when its addressee has
// replied. CrewOverdue returns only open roots, so no state check is needed here.
func nudgeRecipients(x Reader, root CrewMessage) ([]string, error) {
	replied, err := x.CrewRepliedBy(root.Crew, root.ID, root.Rev, root.To)
	if err != nil || replied {
		return nil, err
	}
	leads, err := x.CrewLeads(root.Crew)
	if err != nil {
		return nil, err
	}
	to := []string{root.To}
	for _, l := range leads {
		if l != root.To {
			to = append(to, l)
		}
	}
	if slices.Contains(leads, root.To) {
		to = append(to, root.By)
	}
	return to, nil
}

// nudgeOne records the once-per-recipient marker and, when it is fresh, inserts the nudge.
func nudgeOne(x Tx, root CrewMessage, r string, at time.Time) (CrewMessage, bool, error) {
	n, fresh, err := x.CrewDueNudge(root.Crew, root.ID, root.Rev, r, at)
	if err != nil || !fresh {
		return CrewMessage{}, false, err
	}
	m := CrewMessage{
		Crew: root.Crew, Writer: watcherName, By: watcherName, ID: fmt.Sprintf("w-%d", n), Rev: 1,
		Kind: MsgInfo, State: StateRootOpen, To: r, Scope: root.Scope, Needs: "none",
		Re: root.ID + "@" + strconv.Itoa(root.Rev), Created: at.UTC(),
		Body: fmt.Sprintf("due %s passed with no reply from %s to %s@%d (%s, %s): reply to or ack %s@%d, or revise its due",
			root.Due.UTC().Format(time.RFC3339), root.To, root.ID, root.Rev, root.Kind, root.Scope, root.ID, root.Rev),
	}
	if m.Seq, err = x.CrewInsert(m); err != nil {
		return CrewMessage{}, false, err
	}
	return m, true, nil
}
