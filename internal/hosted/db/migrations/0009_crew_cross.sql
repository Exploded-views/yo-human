-- Hosted mode, schema 9: crew messages across crews.
--
-- crew_messages.crew stays the writer's crew. to_crew is the recipient's crew when it differs from
-- the writer's, and '' otherwise, so every existing row keeps its meaning and no row changes. A
-- message is visible to crew C when crew = C or to_crew = C. The CHECK keeps the two ranges
-- disjoint: a row is never "sent into" its own crew, so no read counts it twice.
--
-- The partial indexes serve the reads of the rows addressed into a crew from outside (the inbox, and
-- the reads by re_id and by scope), each a range of its own merged with the crew's own range, so
-- that no read is an OR over the two columns that SQLite would answer by scanning. The append-only
-- trigger is rebuilt with to_crew in its column list, since SQLite cannot alter a trigger;
-- crew_messages_no_delete is untouched.

ALTER TABLE crew_messages ADD COLUMN to_crew TEXT NOT NULL DEFAULT '' CHECK (to_crew = '' OR to_crew <> crew);

CREATE INDEX crew_messages_by_to_crew ON crew_messages (to_crew, seq) WHERE to_crew <> '';
CREATE INDEX crew_messages_by_to_crew_re ON crew_messages (to_crew, re_id, seq) WHERE to_crew <> '';
CREATE INDEX crew_messages_by_to_crew_scope ON crew_messages (to_crew, scope) WHERE to_crew <> '' AND id <> '';

DROP TRIGGER crew_messages_immutable;

-- Only the derived state of a row may change, and no row is deleted.
CREATE TRIGGER crew_messages_immutable BEFORE UPDATE OF seq, crew, to_crew, writer, id, rev, kind, to_session,
	scope, needs, class, due, eta, re, re_id, dep, sup, model, by_name, via, body, detail, created ON crew_messages
BEGIN
	SELECT RAISE(ABORT, 'crew messages are append-only');
END;
