-- Hosted mode, schema 6: the Duet portal token (F1-portal).
--
-- Cloud clients reach the bus through the operator's Cloudflare MCP portal, which calls with one
-- static upstream bearer. That bearer is Duet's, so it is its own kind of token, 'duet-portal'
-- (prefix yhq_), in the same table and the same live-name space as nodes and desk starters, so
-- `token revoke --name` stays unambiguous. Like a desk starter it has no swarm.
--
-- SQLite cannot widen a CHECK in place, so the table is rebuilt with its rows. The partial unique
-- index is the database's backstop for "one live portal token at a time".

CREATE TABLE tokens_new (
	name      TEXT NOT NULL CHECK (name <> ''),
	kind      TEXT NOT NULL CHECK (kind IN ('node', 'desk-starter', 'duet-portal')),
	swarm     TEXT NOT NULL,
	shown     TEXT NOT NULL,
	hash      TEXT NOT NULL UNIQUE,
	created   TEXT NOT NULL,
	last_used TEXT NOT NULL DEFAULT '',
	revoked   TEXT NOT NULL DEFAULT '',
	-- A node speaks for one swarm; a desk starter and the portal token have none.
	CHECK ((kind = 'node' AND swarm <> '') OR (kind IN ('desk-starter', 'duet-portal') AND swarm = ''))
);

INSERT INTO tokens_new (name, kind, swarm, shown, hash, created, last_used, revoked)
	SELECT name, kind, swarm, shown, hash, created, last_used, revoked FROM tokens;

DROP TABLE tokens;
ALTER TABLE tokens_new RENAME TO tokens;

CREATE UNIQUE INDEX tokens_live_name ON tokens (name) WHERE revoked = '';
CREATE UNIQUE INDEX tokens_live_duet_portal ON tokens (kind) WHERE kind = 'duet-portal' AND revoked = '';
