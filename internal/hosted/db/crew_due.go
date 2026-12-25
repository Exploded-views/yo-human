package db

import (
	"fmt"
	"strconv"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// The due watcher's queries (see bus.DueSweep). due is stored with fmtTime, a fixed-width UTC
// layout, so comparing the text orders by time; an unset due is '' and is left out explicitly.

// overdueQuery's literal state lets SQLite match the partial index crew_messages_due whatever is bound.
const overdueQuery = selCrew + `WHERE id <> '' AND kind IN (?, ?) AND state = 'open' AND due <> '' AND due < ? AND due >= ?
		AND needs <> 'owner' AND to_session <> by_name
		AND rev = (SELECT MAX(r.rev) FROM crew_messages r WHERE r.crew = crew_messages.crew AND r.id = crew_messages.id)
		ORDER BY seq`

// overdueArgs are overdueQuery's arguments, in its order.
func overdueArgs(before, notBefore time.Time) []any {
	return []any{bus.MsgTask, bus.MsgAsk, fmtTime(before), fmtTime(notBefore)}
}

// CrewOverdue lists, across all crews, the latest rev of each task or ask root that is open, has a
// due from notBefore (inclusive) up to before (exclusive), is not waiting on the owner and is not
// addressed to its own author (by), oldest seq first.
func (x *txn) CrewOverdue(before, notBefore time.Time) ([]bus.CrewMessage, error) {
	return x.manyCrew(overdueQuery, overdueArgs(before, notBefore)...)
}

// CrewRepliedBy reports whether author (the by_name column, not the relaying writer) sent any
// message naming that very rev of the root id, id@rev, in re. A message a session token sent for
// another author does not count.
func (x *txn) CrewRepliedBy(crew, id string, rev int, author string) (bool, error) {
	var n int
	// re_id is in the index crew_messages_by_re; re then picks the rev.
	err := x.tx.QueryRowContext(x.ctx, `SELECT COUNT(*) FROM crew_messages WHERE crew = ? AND re_id = ? AND re = ?
		AND by_name = ? AND (writer = by_name OR writer_auth <> 'token')`,
		crew, id, id+"@"+strconv.Itoa(rev), author).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("db: crew replied by: %w", err)
	}
	return n > 0, nil
}

// CrewLeads lists the sessions of crew whose role is lead, sorted.
func (x *txn) CrewLeads(crew string) ([]string, error) {
	rows, err := x.tx.QueryContext(x.ctx, `SELECT session FROM crew_registry WHERE crew = ? AND role = 'lead' ORDER BY session`, crew)
	if err != nil {
		return nil, fmt.Errorf("db: crew leads: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("db: crew leads: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CrewDueNudged reports whether the nudge of root id at rev to recipient is recorded.
func (x *txn) CrewDueNudged(crew, id string, rev int, recipient string) (bool, error) {
	var n int
	err := x.tx.QueryRowContext(x.ctx, `SELECT COUNT(*) FROM crew_due_nudges WHERE crew = ? AND id = ? AND rev = ?
		AND recipient = ?`, crew, id, rev, recipient).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("db: crew due nudged: %w", err)
	}
	return n > 0, nil
}

// CrewDueNudge records that the root id at rev was nudged to recipient, and returns the row's
// number. fresh is false, with no error, when the marker already exists.
func (x *txn) CrewDueNudge(crew, id string, rev int, recipient string, at time.Time) (int64, bool, error) {
	res, err := x.tx.ExecContext(x.ctx, `INSERT INTO crew_due_nudges (crew, id, rev, recipient, nudged) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (crew, id, rev, recipient) DO NOTHING`, crew, id, rev, recipient, fmtTime(at))
	if err != nil {
		return 0, false, fmt.Errorf("db: crew due nudge: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return 0, false, err
	}
	n, err := res.LastInsertId()
	return n, err == nil, err
}
