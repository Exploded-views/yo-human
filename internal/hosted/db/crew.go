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
// that filter is the one rule that keeps one crew's messages from another. A message is visible to
// crew C when crew = C (C wrote it) or to_crew = C (it was sent into C from another crew). The
// exceptions are CrewLatestShort, which is keyed by the writer's crew, and the cursors.

const crewCols = `seq, crew, to_crew, writer, id, rev, kind, to_session, scope, needs, class, due, eta, re, dep, sup, model,
	by_name, via, body, detail, created, state`

const selCrew = "SELECT " + crewCols + " FROM crew_messages "

func scanCrew(r rowScanner) (bus.CrewMessage, error) {
	var m bus.CrewMessage
	var due, eta, created string
	err := r.Scan(&m.Seq, &m.Crew, &m.ToCrew, &m.Writer, &m.ID, &m.Rev, &m.Kind, &m.To, &m.Scope, &m.Needs, &m.Class, &due, &eta, &m.Re,
		&m.Dep, &m.Sup, &m.Model, &m.By, &m.Via, &m.Body, &m.Detail, &created, &m.State)
	if err != nil {
		return bus.CrewMessage{}, err
	}
	m.Due, m.Eta, m.Created, err = parseTimes(due, eta, created)
	return m, err
}

// CrewInsert stores m as a new row and returns its seq. A second (id, rev) is a conflict.
func (x *txn) CrewInsert(m bus.CrewMessage) (int64, error) {
	reID, _, _ := strings.Cut(m.Re, "@")
	res, err := x.tx.ExecContext(x.ctx, `INSERT INTO crew_messages (crew, to_crew, writer, id, rev, kind, to_session, scope, needs, class,
		due, eta, re, re_id, dep, sup, model, by_name, via, body, detail, created, state)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.Crew, m.ToCrew, m.Writer, m.ID, m.Rev, m.Kind, m.To, m.Scope, m.Needs, m.Class, fmtTime(m.Due), fmtTime(m.Eta), m.Re, reID,
		m.Dep, m.Sup, m.Model, m.By, m.Via, m.Body, m.Detail, fmtTime(m.Created), m.State)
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

// Every read below that finds a root by id adds `id <> ''`, so that SQLite may use the partial
// crew_messages_root index (id, rev), and then filters on visibility; a read by re_id or by scope is
// two index ranges merged (one keyed on crew, one on to_crew), never an OR on the two columns, which
// would scan the table.

// crewLatestQuery is the highest rev of the root overall, kept only if it is visible to the crew:
// args id, crew, crew.
const crewLatestQuery = `SELECT ` + crewCols + ` FROM (
	SELECT * FROM crew_messages WHERE id = ? AND id <> '' ORDER BY rev DESC LIMIT 1)
	WHERE crew = ? OR to_crew = ?`

// CrewLatest is the highest rev of the root id overall, if it is visible to crew (crew wrote it, or
// it was sent into crew). A root re-addressed elsewhere in a later rev is not current for a crew
// that cannot see that rev. CrewByScope follows the same rule.
func (x *txn) CrewLatest(crew, id string) (bus.CrewMessage, bool, error) {
	return x.oneCrew(crewLatestQuery, id, crew, crew)
}

// crewAtQuery is one rev of the root, if visible to the crew: args id, rev, crew, crew.
const crewAtQuery = selCrew + `WHERE id = ? AND id <> '' AND rev = ? AND (crew = ? OR to_crew = ?)`

// CrewAt is one rev of the root id visible to crew.
func (x *txn) CrewAt(crew, id string, rev int) (bus.CrewMessage, bool, error) {
	return x.oneCrew(crewAtQuery, id, rev, crew, crew)
}

// CrewLatestShort is the newest short message keyed (writer, kind, re) in crew.
func (x *txn) CrewLatestShort(crew, writer string, kind bus.MsgKind, re string) (bus.CrewMessage, bool, error) {
	return x.oneCrew(selCrew+"WHERE crew = ? AND id = '' AND writer = ? AND kind = ? AND re = ? ORDER BY seq DESC LIMIT 1",
		crew, writer, kind, re)
}

// crewSetStateQuery: args state, id, rev, crew, crew.
const crewSetStateQuery = `UPDATE crew_messages SET state = ? WHERE id = ? AND id <> '' AND rev = ? AND (crew = ? OR to_crew = ?)`

// CrewSetState rewrites one root rev's derived state, and nothing else of it.
func (x *txn) CrewSetState(crew, id string, rev int, s bus.RootState) error {
	res, err := x.tx.ExecContext(x.ctx, crewSetStateQuery, s, id, rev, crew, crew)
	if err != nil {
		return fmt.Errorf("db: set crew state: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("db: set crew state: %w", ErrNotFound)
	}
	return nil
}

// inboxScanQuery finds how far a read may look: the newest seq among the next Scan messages visible
// to the crew after a seq, and how many there are. It is two index ranges (the crew's own rows by
// crew_messages_by_crew, the rows sent into it by crew_messages_by_to_crew), each limited, then
// merged and limited again; an OR on the two columns would make SQLite scan. A row is in only one
// range, since to_crew is empty unless it differs from crew.
const inboxScanQuery = `SELECT COALESCE(MAX(seq), 0), COUNT(*) FROM (SELECT seq FROM (
	SELECT seq FROM (SELECT seq FROM crew_messages WHERE crew = ? AND seq > ? ORDER BY seq LIMIT ?)
	UNION ALL
	SELECT seq FROM (SELECT seq FROM crew_messages WHERE to_crew = ? AND to_crew <> '' AND seq > ? ORDER BY seq LIMIT ?))
	ORDER BY seq LIMIT ?)`

// inboxFilter is the kind and scope filter both of the inbox's ranges apply.
const inboxFilter = `AND (? = '[]' OR kind IN (SELECT value FROM json_each(?)))
		AND (? = '' OR scope = ?)`

// inboxQuery is the reader's rows in two index ranges, merged: the crew's own rows addressed to the
// reader or naming a root it wrote in re (the roots by crew_messages_by_writer, uncorrelated), and
// the rows sent into the crew from outside to the reader.
const inboxQuery = `SELECT ` + crewCols + ` FROM (
	SELECT * FROM (` + selCrew + `WHERE crew = ? AND seq > ? AND seq <= ? AND writer <> ?
		AND (to_session = ? OR re_id IN (SELECT r.id FROM crew_messages r WHERE r.crew = ? AND r.writer = ? AND r.id <> ''))
		` + inboxFilter + `
		ORDER BY seq LIMIT ?)
	UNION ALL
	SELECT * FROM (` + selCrew + `WHERE to_crew = ? AND to_crew <> '' AND seq > ? AND seq <= ? AND writer <> ?
		AND to_session = ?
		` + inboxFilter + `
		ORDER BY seq LIMIT ?))
	ORDER BY seq LIMIT ?`

// inboxScanArgs are inboxScanQuery's arguments, in its order.
func inboxScanArgs(q bus.InboxRead) []any {
	return []any{q.Crew, q.After, q.Scan, q.Crew, q.After, q.Scan, q.Scan}
}

// inboxArgs are inboxQuery's arguments, in its order, for a read bounded at seq bound.
func inboxArgs(q bus.InboxRead, bound int64) []any {
	kinds := "[]"
	if len(q.Kinds) > 0 {
		raw, _ := json.Marshal(q.Kinds) // cannot fail: a list of strings
		kinds = string(raw)
	}
	return []any{
		q.Crew, q.After, bound, q.Reader, q.Reader, q.Crew, q.Reader, kinds, kinds, q.Scope, q.Scope, q.Limit,
		q.Crew, q.After, bound, q.Reader, q.Reader, kinds, kinds, q.Scope, q.Scope, q.Limit,
		q.Limit,
	}
}

// CrewInbox lists the messages addressed to the reader, or naming a root the reader wrote in re,
// after a seq, oldest first, never the reader's own, among the messages visible to q.Crew (its own,
// and those sent into it). It looks at no more than q.Scan of those messages, so a reader with nothing in a long history does not scan it all: Through is the last
// seq looked at (or, with a full page, the last match), and Capped says the cap ended the look.
func (x *txn) CrewInbox(q bus.InboxRead) (bus.InboxPage, error) {
	var bound int64
	var n int
	if err := x.tx.QueryRowContext(x.ctx, inboxScanQuery, inboxScanArgs(q)...).Scan(&bound, &n); err != nil {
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

// crewReplyCountQuery: args crew, id, crew, id.
const crewReplyCountQuery = `SELECT COALESCE(SUM(n), 0) FROM (
	SELECT COUNT(*) AS n FROM crew_messages WHERE crew = ? AND re_id = ?
	UNION ALL
	SELECT COUNT(*) FROM crew_messages WHERE to_crew = ? AND to_crew <> '' AND re_id = ?)`

// CrewReplyCount counts the messages naming the root id in re, at any rev.
func (x *txn) CrewReplyCount(crew, id string) (int, error) {
	var n int
	err := x.tx.QueryRowContext(x.ctx, crewReplyCountQuery, crew, id, crew, id).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("db: count crew replies: %w", err)
	}
	return n, nil
}

// crewRepliesQuery: args crew, id, limit, crew, id, limit, limit.
const crewRepliesQuery = `SELECT ` + crewCols + ` FROM (
	SELECT * FROM (` + selCrew + `WHERE crew = ? AND re_id = ? ORDER BY seq LIMIT ?)
	UNION ALL
	SELECT * FROM (` + selCrew + `WHERE to_crew = ? AND to_crew <> '' AND re_id = ? ORDER BY seq LIMIT ?))
	ORDER BY seq LIMIT ?`

// CrewReplies lists the messages naming the root id in re, at any rev, oldest first.
func (x *txn) CrewReplies(crew, id string, limit int) ([]bus.CrewMessage, error) {
	return x.manyCrew(crewRepliesQuery, crew, id, limit, crew, id, limit, limit)
}

// crewLatestOverall keeps a root row only if it is the highest rev of its id overall.
const crewLatestOverall = `rev = (SELECT MAX(r.rev) FROM crew_messages r WHERE r.id = crew_messages.id AND r.id <> '')`

// crewByScopeQuery: args crew, scope, limit, crew, scope, limit, limit.
const crewByScopeQuery = `SELECT ` + crewCols + ` FROM (
	SELECT * FROM (` + selCrew + `WHERE crew = ? AND scope = ? AND id <> '' AND ` + crewLatestOverall + `
		ORDER BY seq DESC LIMIT ?)
	UNION ALL
	SELECT * FROM (` + selCrew + `WHERE to_crew = ? AND to_crew <> '' AND scope = ? AND id <> '' AND ` + crewLatestOverall + `
		ORDER BY seq DESC LIMIT ?))
	ORDER BY seq DESC LIMIT ?`

// CrewByScope lists the roots with the scope whose highest rev overall is visible to crew, newest
// first (the same rule as CrewLatest).
func (x *txn) CrewByScope(crew, scope string, limit int) ([]bus.CrewMessage, error) {
	return x.manyCrew(crewByScopeQuery, crew, scope, limit, crew, scope, limit, limit)
}

// crewLastSeqQuery: args crew, crew.
const crewLastSeqQuery = `SELECT COALESCE(MAX(seq), 0) FROM (
	SELECT MAX(seq) AS seq FROM crew_messages WHERE crew = ?
	UNION ALL
	SELECT MAX(seq) FROM crew_messages WHERE to_crew = ? AND to_crew <> '')`

// CrewLastSeq is the newest seq visible to crew, 0 for none. It takes the newest of each of the two
// index ranges (the crew's own rows, and the rows sent into it), not an OR that would scan.
func (x *txn) CrewLastSeq(crew string) (int64, error) {
	var n int64
	err := x.tx.QueryRowContext(x.ctx, crewLastSeqQuery, crew, crew).Scan(&n)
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
