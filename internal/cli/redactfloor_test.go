package cli

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// shortWarningLines are the stderr lines that warn of a short stored value.
func shortWarningLines(stderr string) []string {
	var lines []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, `warning: secret "short-one"`) {
			lines = append(lines, l)
		}
	}
	return lines
}

// sentTitles is the title of every message the phone and the pager were given.
func sentTitles(fk fakeSet) []string {
	var titles []string
	for _, name := range []string{"phone", "pager"} {
		for _, m := range fk[name].Sent {
			titles = append(titles, m.Title)
		}
	}
	return titles
}

// A stored value shorter than 12 bytes is never matched: a 4-byte value is a word in ordinary text,
// and replacing it would garble the message and cry wolf.
func TestAShortStoredValueIsNotRedacted(t *testing.T) {
	s, fk := notifySandbox(t)
	s.do("tide\n", "secret", "set", "short-one").succeeds(t, "set a short value")
	r := s.do("", "notify", "--level", "page", "--title", "Low tide at 6", "--ask", "a")
	expect(t, r.code == ExitOK, "notify: %+v", r)
	titles := sentTitles(fk)
	expect(t, len(titles) > 0, "nothing was sent")
	for _, title := range titles {
		mustContain(t, "sent title", title, "Low tide at 6")
	}
	mustNotContain(t, "stderr", r.err, "held the value of a secret")
}

// The warning for a short value names the entry and never its value or its length, in text and in
// the --json warnings list.
func TestAShortStoredValueIsNamedNeverShown(t *testing.T) {
	s, _ := notifySandbox(t)
	s.do("tide\n", "secret", "set", "short-one").succeeds(t, "set a short value")
	r := s.do("", "notify", "--level", "page", "--title", "Low tide at 6", "--ask", "a")
	expect(t, r.code == ExitOK, "notify: %+v", r)
	mustContain(t, "stderr", r.err, `secret "short-one" is shorter than 12 bytes`)
	mustNotContain(t, "stderr", r.err, "tide", "4 bytes")
	const what = `secret "short-one" is shorter than 12 bytes, so it is not redacted from messages`
	expect(t, slices.Contains(strings.Split(r.err, "\n"), "warning: "+what),
		"stderr = %q, want one line to equal %q", r.err, "warning: "+what)

	r = s.do("", "notify", "--level", "page", "--title", "Low tide at 7", "--ask", "a", "--dedup-key", "j", "--json")
	expect(t, r.code == ExitOK, "notify --json: %+v", r)
	var obj struct{ Warnings []struct{ What string } }
	expect(t, json.Unmarshal([]byte(r.out), &obj) == nil, "stdout is not one JSON object: %q", r.out)
	var whats []string
	for _, w := range obj.Warnings {
		whats = append(whats, w.What)
	}
	joined := strings.Join(whats, "\n")
	mustContain(t, "warnings", joined, `secret "short-one" is shorter than 12 bytes`)
	mustNotContain(t, "warnings", joined, "tide", "4 bytes")
	expect(t, slices.Contains(whats, what), "warnings = %q, want one to equal %q", whats, what)
}

// An entry whose stored value is empty has nothing to redact and nothing to rotate, so it gets no
// short-value warning.
func TestAnEmptyStoredValueGetsNoFloorWarning(t *testing.T) {
	s, _ := notifySandbox(t)
	body, err := os.ReadFile(s.secretsFile())
	expect(t, err == nil, "read secrets: %v", err)
	write(t, s.secretsFile(), string(body)+"empty-one: \"\"\n")
	r := s.notify("page")
	expect(t, r.code == ExitOK, "notify: %+v", r)
	mustNotContain(t, "stderr", r.err, "empty-one")
}

// The short-value warning depends only on what is stored: a message that holds the value gets the
// same warning as one that does not, so it is no oracle for a guess.
func TestTheShortValueWarningDoesNotDependOnTheMessage(t *testing.T) {
	s, _ := notifySandbox(t)
	s.do("tide\n", "secret", "set", "short-one").succeeds(t, "set a short value")
	with := s.do("", "notify", "--level", "page", "--title", "t", "--ask", "a", "--dedup-key", "k1", "--body", "the tide is low")
	without := s.do("", "notify", "--level", "page", "--title", "t", "--ask", "a", "--dedup-key", "k2", "--body", "calm seas")
	expect(t, with.code == ExitOK && without.code == ExitOK, "notify: %+v / %+v", with, without)
	a, b := shortWarningLines(with.err), shortWarningLines(without.err)
	expect(t, len(a) > 0, "no short-value warning when the message holds the value: %q", with.err)
	expect(t, strings.Join(a, "\n") == strings.Join(b, "\n"), "warnings differ: %q vs %q", a, b)
}

// The floor is 12 bytes: 11 bytes are left alone, 12 are replaced.
func TestTheFloorIsTwelveBytes(t *testing.T) {
	s, fk := notifySandbox(t)
	s.do("QWERTYUIOPA\n", "secret", "set", "eleven-b").succeeds(t, "set an 11-byte value")
	s.do("ZXCVBNMLKJHG\n", "secret", "set", "twelve-b").succeeds(t, "set a 12-byte value")
	r := s.do("", "notify", "--level", "page", "--title", "t", "--ask", "a",
		"--body", "eleven QWERTYUIOPA twelve ZXCVBNMLKJHG end")
	expect(t, r.code == ExitOK, "notify: %+v", r)
	expect(t, len(fk["phone"].Sent) > 0, "the phone was sent nothing")
	for _, m := range fk["phone"].Sent {
		mustContain(t, "phone body", m.Body, "QWERTYUIOPA", "REDACTED")
		mustNotContain(t, "phone body", m.Body, "ZXCVBNMLKJHG")
	}
	mustContain(t, "stderr", r.err, "held the value of a secret")
}

// A real credential (40 bytes) is still replaced in every field, and a short value stored beside it
// changes nothing about that; the warnings name neither the long entry nor its value.
func TestALongRealSecretIsStillRedactedEverywhere(t *testing.T) {
	s, fk := notifySandbox(t)
	v := "FAKE-ABCDEFGHIJKLMNOPQRSTUVWXYZ012345678" // 5 + 35 bytes
	expect(t, len(v) == 40, "test value is %d bytes", len(v))
	s.do(v+"\n", "secret", "set", "long-token").succeeds(t, "set a long value")
	s.do("tide\n", "secret", "set", "short-one").succeeds(t, "set a short value")
	r := s.do("", "notify", "--level", "page", "--title", "token "+v, "--ask", "rotate "+v, "--body", "the key is "+v,
		"--link", "https://example.com/x?k="+v, "--action", v+"=https://example.com/a?"+v, "--dedup-key", "k-"+v,
		"--project", "p-"+v, "--agent", "a-"+v)
	expect(t, r.code == ExitOK, "notify: %+v", r)
	mustContain(t, "stderr", r.err, "held the value of a secret")
	mustNotContain(t, "stderr", r.err, "long-token")
	mustNotContain(t, "output", r.out+r.err, v)
	for _, name := range []string{"phone", "pager"} {
		for _, sent := range fk[name].Sent {
			mustNotContain(t, name+" message", messageText(sent), v)
		}
	}
}

// With only the sandbox's own secrets (FAKE-NTFY-TOPIC is 15 bytes, FAKE-PD-CRITICAL 16), nothing
// is short, so no floor warning is given.
func TestNoShortValueNoFloorWarning(t *testing.T) {
	s, _ := notifySandbox(t)
	r := s.notify("page")
	expect(t, r.code == ExitOK, "notify: %+v", r)
	mustNotContain(t, "stderr", r.err, "is shorter than 12 bytes")
}
