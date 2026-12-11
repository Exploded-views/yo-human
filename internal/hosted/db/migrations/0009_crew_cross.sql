-- Hosted mode, schema 9: crew messages across crews.
--
-- crew_messages.crew stays the writer's crew. to_crew is the recipient's crew when it differs from
-- the writer's, and '' otherwise, so every existing row keeps its meaning and no row changes. A
-- message is visible to crew C when crew = C or to_crew = C.
--
-- The partial index serves the inbox's second range (the rows addressed into a crew from outside),
-- so that the read stays index-driven. The append-only trigger is rebuilt with to_crew in its column
-- list, since SQLite cannot alter a trigger; crew_messages_no_delete is untouched.

ALTER TABLE crew_messages ADD COLUMN to_crew TEXT NOT NULL DEFAULT '';

CREATE INDEX crew_messages_by_to_crew ON crew_messages (to_crew, seq) WHERE to_crew <> '';

DROP TRIGGER crew_messages_immutable;

-- Only the derived state of a row may change, and no row is deleted.
CREATE TRIGGER crew_messages_immutable BEFORE UPDATE OF seq, crew, to_crew, writer, id, rev, kind, to_session,
	scope, needs, class, due, eta, re, re_id, dep, sup, model, by_name, via, body, detail, created ON crew_messages
BEGIN
	SELECT RAISE(ABORT, 'crew messages are append-only');
END;
