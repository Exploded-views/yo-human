-- Hosted mode, schema 9: per-session bus tokens.
--
-- A session token is a node token bound to one registry row: kind 'node', swarm the session's crew
-- at mint, and session the registry session. The bus takes the sender (and the reader) from it, so
-- the holder cannot write as, or read the inbox of, another session. A crew token keeps
-- session = ''. The verifier re-reads the registry row on every call, so the token of a session
-- that is removed or moved to another crew is refused on the next call. Registering a REMOVED
-- session again revokes its old token for good. The token of a moved session is refused while the
-- session is in the other crew, and rotate mints for that crew.
--
-- SQLite cannot add a CHECK that spans columns in place, so the table is rebuilt with its rows,
-- as schema 8 did. The unique index is partial because crew tokens (session = '') and revoked
-- tokens must repeat: it holds only "one live token per session".
--
-- crew_messages gains writer_auth: 'token' when the writer was proven by a session token, 'claimed'
-- when it was only named. Like every other column it never changes, so the append-only trigger is
-- recreated to cover it; only the derived state may still change.

CREATE TABLE tokens_new (
	name      TEXT NOT NULL CHECK (name <> ''),
	kind      TEXT NOT NULL CHECK (kind IN ('node', 'desk-starter', 'duet-portal')),
	swarm     TEXT NOT NULL,
	shown     TEXT NOT NULL,
	hash      TEXT NOT NULL UNIQUE,
	created   TEXT NOT NULL,
	last_used TEXT NOT NULL DEFAULT '',
	revoked   TEXT NOT NULL DEFAULT '',
	session   TEXT NOT NULL DEFAULT '',
	-- A node speaks for one swarm; a desk starter and the portal token have none.
	CHECK ((kind = 'node' AND swarm <> '') OR (kind IN ('desk-starter', 'duet-portal') AND swarm = '')),
	-- Only a node token can be bound to a session.
	CHECK (session = '' OR kind = 'node')
);

INSERT INTO tokens_new (name, kind, swarm, shown, hash, created, last_used, revoked, session)
	SELECT name, kind, swarm, shown, hash, created, last_used, revoked, '' FROM tokens;

DROP TABLE tokens;
ALTER TABLE tokens_new RENAME TO tokens;

CREATE UNIQUE INDEX tokens_live_name ON tokens (name) WHERE revoked = '';
CREATE UNIQUE INDEX tokens_live_duet_portal ON tokens (kind) WHERE kind = 'duet-portal' AND revoked = '';
CREATE UNIQUE INDEX tokens_live_session ON tokens (session) WHERE session <> '' AND revoked = '';

ALTER TABLE crew_messages ADD COLUMN writer_auth TEXT NOT NULL DEFAULT 'claimed'
	CHECK (writer_auth IN ('claimed', 'token'));

DROP TRIGGER crew_messages_immutable;
CREATE TRIGGER crew_messages_immutable BEFORE UPDATE OF seq, crew, writer, id, rev, kind, to_session,
	scope, needs, class, due, eta, re, re_id, dep, sup, model, by_name, via, body, detail, created, writer_auth ON crew_messages
BEGIN
	SELECT RAISE(ABORT, 'crew messages are append-only');
END;
