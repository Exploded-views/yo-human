-- Hosted mode, schema 6: crew messages on the bus, within one crew (M3.5 slice s1).
--
-- crew_registry is the projection of the crews' registry.json that the packet's token step writes
-- (`yo-human-hosted registry set`, never over MCP). A session belongs to exactly one crew, and its
-- id prefix is unique fleet-wide: both are the primary key and a UNIQUE column. A node token's
-- swarm is the crew.
--
-- crew_messages holds every message, long and short, one row each, in seq order. A row never
-- changes except its derived state, and is never deleted: a higher rev, or a short message with
-- new content, is a new row, so the history is kept. A long kind has an id and a rev (rev 0 and
-- id '' on a short kind) and a state (open, acked, done, revoked or superseded; '' on a short
-- kind). re_id is the id part of re, for the thread queries. to_session is `to`.
--
-- crew_cursors is each reader's stored cursor per lane. The cursor moves only when the reader
-- acks (CrewSetCursor never lowers it); reading moves nothing.

CREATE TABLE crew_registry (
	session TEXT PRIMARY KEY CHECK (session <> ''),
	crew    TEXT NOT NULL CHECK (crew <> ''),
	prefix  TEXT NOT NULL UNIQUE CHECK (prefix <> ''),
	role    TEXT NOT NULL CHECK (role IN ('member', 'lead'))
);

CREATE TABLE crew_messages (
	seq        INTEGER PRIMARY KEY AUTOINCREMENT,
	crew       TEXT NOT NULL CHECK (crew <> ''),
	writer     TEXT NOT NULL CHECK (writer <> ''),
	id         TEXT NOT NULL,
	rev        INTEGER NOT NULL,
	kind       TEXT NOT NULL CHECK (kind <> ''),
	to_session TEXT NOT NULL,
	scope      TEXT NOT NULL,
	needs      TEXT NOT NULL,
	class      TEXT NOT NULL,
	due        TEXT NOT NULL,
	eta        TEXT NOT NULL,
	re         TEXT NOT NULL,
	re_id      TEXT NOT NULL,
	dep        TEXT NOT NULL,
	sup        TEXT NOT NULL,
	model      TEXT NOT NULL,
	by_name    TEXT NOT NULL,
	via        TEXT NOT NULL,
	body       TEXT NOT NULL,
	detail     TEXT NOT NULL,
	created    TEXT NOT NULL,
	state      TEXT NOT NULL CHECK (state IN ('', 'open', 'acked', 'done', 'revoked', 'superseded')),
	CHECK ((id = '') = (rev = 0)),
	CHECK ((id = '') = (state = ''))
);
CREATE UNIQUE INDEX crew_messages_root ON crew_messages (id, rev) WHERE id <> '';
CREATE INDEX crew_messages_by_crew ON crew_messages (crew, seq);
CREATE INDEX crew_messages_by_to ON crew_messages (crew, to_session, seq);
CREATE INDEX crew_messages_by_re ON crew_messages (crew, re_id, seq);
CREATE INDEX crew_messages_by_scope ON crew_messages (crew, scope) WHERE id <> '';
CREATE INDEX crew_messages_by_writer ON crew_messages (crew, writer) WHERE id <> '';
CREATE INDEX crew_messages_short ON crew_messages (crew, writer, kind, re) WHERE id = '';

-- Only the derived state of a row may change, and no row is deleted.
CREATE TRIGGER crew_messages_immutable BEFORE UPDATE OF seq, crew, writer, id, rev, kind, to_session,
	scope, needs, class, due, eta, re, re_id, dep, sup, model, by_name, via, body, detail, created ON crew_messages
BEGIN
	SELECT RAISE(ABORT, 'crew messages are append-only');
END;

CREATE TRIGGER crew_messages_no_delete BEFORE DELETE ON crew_messages
BEGIN
	SELECT RAISE(ABORT, 'crew messages are append-only');
END;

CREATE TABLE crew_cursors (
	crew   TEXT NOT NULL CHECK (crew <> ''),
	reader TEXT NOT NULL CHECK (reader <> ''),
	lane   TEXT NOT NULL CHECK (lane <> ''),
	acked  INTEGER NOT NULL CHECK (acked >= 0),
	PRIMARY KEY (crew, reader, lane)
) WITHOUT ROWID;
