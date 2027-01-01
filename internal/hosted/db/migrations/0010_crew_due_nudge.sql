-- Hosted mode, schema 10: the due watcher's memory.
--
-- crew_due_nudges has one row per (root id, rev, recipient) the watcher has nudged, so a line is
-- nudged at most once per rev and recipient. n is the row's number and names the nudge message
-- (w-<n>). The row is written in the same transaction as the nudge message it stands for.

CREATE TABLE crew_due_nudges (
	n         INTEGER PRIMARY KEY AUTOINCREMENT,
	crew      TEXT NOT NULL CHECK (crew <> ''),
	id        TEXT NOT NULL CHECK (id <> ''),
	rev       INTEGER NOT NULL,
	recipient TEXT NOT NULL CHECK (recipient <> ''),
	nudged    TEXT NOT NULL,
	UNIQUE (crew, id, rev, recipient)
);

-- The sweep reads the open roots that carry a due; this keeps that read off a scan of the table.
CREATE INDEX crew_messages_due ON crew_messages (due) WHERE id <> '' AND due <> '' AND state = 'open';
