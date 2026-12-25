package db_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// Schema 10 is the session tokens' 0009 followed by the due watcher's 0010. These tests take a bus
// from schema 8 and from schema 9 to it, and check what a failed or refused upgrade leaves behind.

// migrateRaw runs one shipped migration file on a raw connection and sets user_version.
func migrateRaw(t *testing.T, path string, version int, file string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("migrations", filepath.Base(file)))
	if err != nil {
		t.Fatal(err)
	}
	rawExec(t, path, string(body), "PRAGMA user_version = "+strconv.Itoa(version))
}

// v9WithTokens is v8WithCrew at schema 9, with a live token bound to session a and one crew message
// that a's session token sent (aa-9).
func v9WithTokens(t *testing.T) string {
	t.Helper()
	path := v8WithCrew(t)
	migrateRaw(t, path, 9, "0009_session_tokens.sql")
	rawExec(t, path,
		"INSERT INTO tokens (name, kind, swarm, shown, hash, created, session) VALUES ('a', 'node', 'crew', 'yhn_ssss', 'hash-session', '2026-10-05T00:00:00.000000000Z', 'a')",
		`INSERT INTO crew_messages (crew, writer, id, rev, kind, to_session, scope, needs, class, due, eta,
			re, re_id, dep, sup, model, by_name, via, body, detail, created, state, writer_auth)
			VALUES ('crew', 'a', 'aa-9', 1, 'info', 'b', 'repo#1', 'none', '', '', '',
			'', '', '', '', '', 'a', '', 'signed words', '', '2026-10-05T00:00:00.000000000Z', 'open', 'token')`)
	return path
}

// refusedBy0010 checks that opening the database fails in migration 0010. The match includes the
// word migration, because the test's own name, and so its directory, holds the number.
func refusedBy0010(t *testing.T, path string) {
	t.Helper()
	d, err := db.Open(path)
	if err == nil {
		_ = d.Close()
		t.Fatal("the upgrade succeeded over the obstacle")
	}
	if !strings.Contains(err.Error(), "migration 0010") {
		t.Errorf("err = %v, want it to name migration 0010", err)
	}
}

// dueTables counts the tables named crew_due_nudges.
func dueTables(t *testing.T, path string) string {
	t.Helper()
	return scalar(t, path, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'crew_due_nudges'")
}

func TestMigration0010TakesASchema8BusToTheTokensAndTheWatcherInOneStart(t *testing.T) {
	path := v8WithCrew(t)
	before := dump(t, path)
	d := upgrade(t, path)
	eqs(t, "the crew's rows after the upgrade", dump(t, path), before)
	allClaimed(t, path)
	latestVerified(t, d, "aa-1", false)
	latestVerified(t, d, "bb-1", false)
	eqs(t, "tokens.session columns", scalar(t, path, "SELECT count(*) FROM pragma_table_info('tokens') WHERE name = 'session'"), "1")
	eqs(t, "crew_due_nudges tables", dueTables(t, path), "1")
	eqs(t, "crew_due_nudges rows", scalar(t, path, "SELECT count(*) FROM crew_due_nudges"), "0")
}

// checkSessionToken checks that the token bound to session a is still live and bound.
func checkSessionToken(t *testing.T, d *db.DB) {
	t.Helper()
	n, ok, err := d.NodeByHash("hash-session")
	if err != nil || !ok || n.Session != "a" || !n.Revoked.IsZero() {
		t.Errorf("the session token after the upgrade: %+v ok=%v err=%v, want session a, not revoked", n, ok, err)
	}
}

// checkFirstDueNudge checks that the new table numbers from 1 and marks a nudge once.
func checkFirstDueNudge(t *testing.T, d *db.DB) {
	t.Helper()
	must(t, d.Tx(context.Background(), func(x bus.Tx) error {
		n, fresh, err := x.CrewDueNudge("crew", "aa-9", 1, "b", t0)
		eqs(t, "the first nudge", []any{n, fresh, err}, []any{int64(1), true, nil})
		_, fresh, err = x.CrewDueNudge("crew", "aa-9", 1, "b", t0)
		eqs(t, "the same nudge again", []any{fresh, err}, []any{false, nil})
		return nil
	}))
}

func TestMigration0010KeepsSessionTokensAndTheirMessages(t *testing.T) {
	path := v9WithTokens(t)
	before := dump(t, path)
	const tokenRows = "SELECT count(*) FROM tokens"
	tokens := scalar(t, path, tokenRows)
	d := upgrade(t, path)
	eqs(t, "the crew's rows after the upgrade", dump(t, path), before)
	checkSessionToken(t, d)
	eqs(t, "token rows", scalar(t, path, tokenRows), tokens)
	latestVerified(t, d, "aa-9", true)
	latestVerified(t, d, "aa-1", false)
	appendOnly(t, path, "UPDATE crew_messages SET body = 'x' WHERE seq = 1")
	appendOnly(t, path, "UPDATE crew_messages SET writer_auth = 'claimed' WHERE id = 'aa-9'")
	checkFirstDueNudge(t, d)
}

// A build that shipped the watcher's table as its own 0009 existed only on a branch. A bus it
// upgraded says schema 9 but lacks the tokens' columns, so opening it quietly would be wrong: the
// open fails and changes nothing.
func TestMigration0010RefusesABusThatTookTheWatchersOwn0009(t *testing.T) {
	path := v8WithCrew(t)
	migrateRaw(t, path, 9, "0010_crew_due_nudge.sql")
	before := dump(t, path)
	refusedBy0010(t, path)
	if v := userVersion(t, path); v != 9 {
		t.Errorf("user_version = %d, want 9", v)
	}
	eqs(t, "the crew's rows", dump(t, path), before)
	eqs(t, "crew_due_nudges tables", dueTables(t, path), "1")
}

// 0009 and 0010 run in one transaction: when 0010 fails, nothing of 0009 stays.
func TestAFailing0010TakesBack0009Too(t *testing.T) {
	path := v8WithCrew(t)
	rawExec(t, path, "CREATE TABLE crew_due_nudges (x INTEGER)")
	before := dump(t, path)
	refusedBy0010(t, path)
	untouchedV8(t, path, before)
}
