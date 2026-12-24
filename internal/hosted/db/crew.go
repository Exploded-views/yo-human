package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// The crew messages (M3.5 slice s1). Every read takes the caller's crew and filters on it in SQL:
// that filter is the one rule that keeps one crew's messages from another.

const crewCols = `seq, crew, writer, id, rev, kind, to_session, scope, needs, class, due, eta, re, dep, sup, model,
	by_name, via, body, detail, created, state, writer_auth`

const selCrew = "SELECT " + crewCols + " FROM crew_messages "

func scanCrew(r rowScanner) (bus.CrewMessage, error) {
	var m bus.CrewMessage
	var due, eta, created, auth string
	err := r.Scan(&m.Seq, &m.Crew, &m.Writer, &m.ID, &m.Rev, &m.Kind, &m.To, &m.Scope, &m.Needs, &m.Class, &due, &eta, &m.Re,
		&m.Dep, &m.Sup, &m.Model, &m.By, &m.Via, &m.Body, &m.Detail, &created, &m.State, &auth)
	if err != nil {
		return bus.CrewMessage{}, err
	}
	m.WriterVerified = auth == "token"
	m.Due, m.Eta, m.Created, err = parseTimes(due, eta, created)
	return m, err
}

// CrewInsert stores m as a new row and returns its seq. A second (id, rev) is a conflict.
func (x *txn) CrewInsert(m bus.CrewMessage) (int64, error) {
	reID, _, _ := strings.Cut(m.Re, "@")
	auth := "claimed"
	if m.WriterVerified {
		auth = "token"
	}
	res, err := x.tx.ExecContext(x.ctx, `INSERT INTO crew_messages (crew, writer, id, rev, kind, to_session, scope, needs, class,
		due, eta, re, re_id, dep, sup, model, by_name, via, body, detail, created, state, writer_auth)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.Crew, m.Writer, m.ID, m.Rev, m.Kind, m.To, m.Scope, m.Needs, m.Class, fmtTime(m.Due), fmtTime(m.Eta), m.Re, reID,
		m.Dep, m.Sup, m.Model, m.By, m.Via, m.Body, m.Detail, fmtTime(m.Created), m.State, auth)
	if err != nil {
		return 0, fmt.Errorf("db: insert crew message: %w", err)
	}
	return res.LastInsertId()
}

func (x *txn) oneCrew(query string, args ...any) (bus.CrewMessage, bool, error) {
	m, err := scanCrew(x.tx.QueryRowContext(x.ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return bus.CrewMessage{}, false, nil
	}
	if err != nil {
		return bus.CrewMessage{}, false, fmt.Errorf("db: read crew message: %w", err)
	}
	return m, true, nil
}

func (x *txn) manyCrew(query string, args ...any) ([]bus.CrewMessage, error) {
	rows, err := x.tx.QueryContext(x.ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("db: list crew messages: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []bus.CrewMessage
	for rows.Next() {
		m, err := scanCrew(rows)
		if err != nil {
			return nil, fmt.Errorf("db: list crew messages: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CrewLatest is the highest rev of the root id in crew.
func (x *txn) CrewLatest(crew, id string) (bus.CrewMessage, bool, error) {
	return x.oneCrew(selCrew+"WHERE crew = ? AND id = ? ORDER BY rev DESC LIMIT 1", crew, id)
}

// CrewAt is one rev of the root id in crew.
func (x *txn) CrewAt(crew, id string, rev int) (bus.CrewMessage, bool, error) {
	return x.oneCrew(selCrew+"WHERE crew = ? AND id = ? AND rev = ?", crew, id, rev)
}

// CrewLatestShort is the newest short message keyed (writer, kind, re) in crew.
func (x *txn) CrewLatestShort(crew, writer string, kind bus.MsgKind, re string) (bus.CrewMessage, bool, error) {
	return x.oneCrew(selCrew+"WHERE crew = ? AND id = '' AND writer = ? AND kind = ? AND re = ? ORDER BY seq DESC LIMIT 1",
		crew, writer, kind, re)
}

// CrewSetState rewrites one root rev's derived state, and nothing else of it.
func (x *txn) CrewSetState(crew, id string, rev int, s bus.RootState) error {
	res, err := x.tx.ExecContext(x.ctx, `UPDATE crew_messages SET state = ? WHERE crew = ? AND id = ? AND rev = ?`, s, crew, id, rev)
	if err != nil {
		return fmt.Errorf("db: set crew state: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("db: set crew state: %w", ErrNotFound)
	}
	return nil
}

// inboxScanQuery finds how far a read may look: the newest seq among the next Scan messages of the
// crew after a seq, and how many there are.
const inboxScanQuery = `SELECT COALESCE(MAX(seq), 0), COUNT(*) FROM
	(SELECT seq FROM crew_messages WHERE crew = ? AND seq > ? ORDER BY seq LIMIT ?)`

const inboxQuery = selCrew + `WHERE crew = ? AND seq > ? AND seq <= ? AND writer <> ?
	AND (to_session = ? OR (writer <> 'watcher' AND re_id IN (SELECT r.id FROM crew_messages r WHERE r.crew = ? AND r.writer = ? AND r.id <> '')))
	AND (? = '[]' OR kind IN (SELECT value FROM json_each(?)))
	AND (? = '' OR scope = ?)
	ORDER BY seq LIMIT ?`

// inboxArgs are inboxQuery's arguments, in its order, for a read bounded at seq bound.
func inboxArgs(q bus.InboxRead, bound int64) []any {
	kinds := "[]"
	if len(q.Kinds) > 0 {
		raw, _ := json.Marshal(q.Kinds) // cannot fail: a list of strings
		kinds = string(raw)
	}
	return []any{q.Crew, q.After, bound, q.Reader, q.Reader, q.Crew, q.Reader, kinds, kinds, q.Scope, q.Scope, q.Limit}
}

// CrewInbox lists the messages addressed to the reader, or naming a root the reader wrote in re,
// except the due watcher's lines to others, after a seq, oldest first, never the reader's own. It looks at no more than q.Scan of the crew's
// messages, so a reader with nothing in a long history does not scan it all: Through is the last
// seq looked at (or, with a full page, the last match), and Capped says the cap ended the look.
func (x *txn) CrewInbox(q bus.InboxRead) (bus.InboxPage, error) {
	var bound int64
	var n int
	if err := x.tx.QueryRowContext(x.ctx, inboxScanQuery, q.Crew, q.After, q.Scan).Scan(&bound, &n); err != nil {
		return bus.InboxPage{}, fmt.Errorf("db: scan crew inbox: %w", err)
	}
	if n == 0 {
		return bus.InboxPage{Through: q.After}, nil
	}
	msgs, err := x.manyCrew(inboxQuery, inboxArgs(q, bound)...)
	if err != nil {
		return bus.InboxPage{}, err
	}
	page := bus.InboxPage{Messages: msgs, Through: bound, Capped: n >= q.Scan}
	if len(msgs) > 0 && len(msgs) == q.Limit {
		page.Through, page.Capped = msgs[len(msgs)-1].Seq, false
	}
	return page, nil
}

// CrewReplyCount counts the messages naming the root id in re, at any rev.
func (x *txn) CrewReplyCount(crew, id string) (int, error) {
	var n int
	err := x.tx.QueryRowContext(x.ctx, `SELECT COUNT(*) FROM crew_messages WHERE crew = ? AND re_id = ?`, crew, id).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("db: count crew replies: %w", err)
	}
	return n, nil
}

// CrewReplies lists the messages naming the root id in re, at any rev, oldest first.
func (x *txn) CrewReplies(crew, id string, limit int) ([]bus.CrewMessage, error) {
	return x.manyCrew(selCrew+"WHERE crew = ? AND re_id = ? ORDER BY seq LIMIT ?", crew, id, limit)
}

// CrewByScope lists the latest rev of each root with the scope, newest first.
func (x *txn) CrewByScope(crew, scope string, limit int) ([]bus.CrewMessage, error) {
	return x.manyCrew(selCrew+`WHERE crew = ? AND scope = ? AND id <> '' AND rev =
		(SELECT MAX(r.rev) FROM crew_messages r WHERE r.crew = crew_messages.crew AND r.id = crew_messages.id)
		ORDER BY seq DESC LIMIT ?`, crew, scope, limit)
}

// CrewLastSeq is the newest seq in crew, 0 for none.
func (x *txn) CrewLastSeq(crew string) (int64, error) {
	var n int64
	err := x.tx.QueryRowContext(x.ctx, `SELECT COALESCE(MAX(seq), 0) FROM crew_messages WHERE crew = ?`, crew).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("db: crew last seq: %w", err)
	}
	return n, nil
}

// CrewCursor is a reader's stored cursor on a lane, 0 for none.
func (x *txn) CrewCursor(crew, reader, lane string) (int64, error) {
	var n int64
	err := x.tx.QueryRowContext(x.ctx, `SELECT acked FROM crew_cursors WHERE crew = ? AND reader = ? AND lane = ?`,
		crew, reader, lane).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("db: crew cursor: %w", err)
	}
	return n, nil
}

// CrewSetCursor raises a reader's cursor to seq. It never lowers it.
func (x *txn) CrewSetCursor(crew, reader, lane string, seq int64) error {
	_, err := x.tx.ExecContext(x.ctx, `INSERT INTO crew_cursors (crew, reader, lane, acked) VALUES (?, ?, ?, ?)
		ON CONFLICT (crew, reader, lane) DO UPDATE SET acked = MAX(acked, excluded.acked)`, crew, reader, lane, seq)
	if err != nil {
		return fmt.Errorf("db: set crew cursor: %w", err)
	}
	return nil
}
