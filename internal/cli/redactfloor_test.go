package cli

import (
	"encoding/json"
	"fmt"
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
	expect(t, len(shortWarningLines(r.err)) == 1, "stderr = %q, want one short-value warning", r.err)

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
	expect(t, len(a) == 1, "short-value warnings when the message holds the value: %q, want one", a)
	expect(t, len(b) == 1, "short-value warnings when it does not: %q, want one", b)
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
	// The 11-byte entry is warned of once, exactly; the 12-byte one is at the floor and is not.
	const eleven = `warning: secret "eleven-b" is shorter than 12 bytes, so it is not redacted from messages`
	n := 0
	for _, l := range strings.Split(r.err, "\n") {
		if l == eleven {
			n++
		}
		mustNotContain(t, "stderr line", l, `"twelve-b"`)
	}
	expect(t, n == 1, "stderr = %q, want the eleven-b warning exactly once", r.err)
}

// A resolve with a note redacts too, so it warns of a short entry, once, whatever the note says.
func TestAResolveNoteWarnsOfAShortValueOnce(t *testing.T) {
	s, fk := notifySandbox(t)
	s.scaleDeadline()
	s.do("tide\n", "secret", "set", "short-one").succeeds(t, "set a short value")
	open := s.do("", "notify", "--level", "page", "--title", "t", "--ask", "a", "--dedup-key", "k1")
	expect(t, open.code == ExitOK && strings.HasPrefix(open.out, "RESULT delivered"),
		"open an incident: %+v", open)
	r := s.do("", "resolve", "--dedup-key", "k1", "--note", "low tide")
	expect(t, r.code == ExitOK, "resolve: %+v", r)
	mustContain(t, "resolve", r.out, "RESULT resolved")
	expect(t, len(shortWarningLines(r.err)) == 1, "stderr = %q, want one short-value warning", r.err)
	notes := 0
	for _, sent := range fk["phone"].Sent {
		if strings.Contains(sent.Body+sent.Title+sent.Ask, "low tide") {
			notes++
		}
	}
	expect(t, notes > 0, "no phone message carried the note, tide intact")
}

// A notify refused for a missing --confirm sends nothing and redacts nothing, so it prints no
// short-value warning; with --json it leaves stderr empty.
func TestARefusedConfirmGivesNoShortValueWarning(t *testing.T) {
	s, fk := confirmSandbox(t)
	s.do("tide\n", "secret", "set", "short-one").succeeds(t, "set a short value")
	r := s.notify("page")
	r.fails(t, "page without --confirm", ExitUsage, `level "page" needs --confirm page`)
	expect(t, len(shortWarningLines(r.err)) == 0, "stderr = %q, want no short-value warning", r.err)
	mustNotContain(t, "stderr", r.err, "short-one", "shorter than 12 bytes")
	r = s.notify("page", "--dedup-key", "j", "--json")
	expect(t, r.code == ExitUsage, "page --json without --confirm: %+v; want exit 64", r)
	expect(t, r.err == "", "stderr = %q, want it empty under --json", r.err)
	// Under --json a warning goes into the stdout object, not stderr, so check stdout too.
	mustNotContain(t, "--json stdout", r.out, "short-one", "shorter than 12 bytes")
	sentNothing(t, s, fk, "a refused confirm")
}

// Short entries are warned of in name order, whatever order the file or the map gives.
func TestShortValueWarningsAreInNameOrder(t *testing.T) {
	s, _ := notifySandbox(t)
	s.scaleDeadline()
	for _, name := range []string{"y-short", "c-short", "a-short", "z-short", "b-short", "x-short"} {
		s.do("abc1\n", "secret", "set", name).succeeds(t, "set "+name)
	}
	want := []string{"a-short", "b-short", "c-short", "x-short", "y-short", "z-short"}
	// Go randomizes only where a map's iteration starts, so an unsorted list can still come out in
	// name order by luck. The short names sort on both sides of the sandbox's own secrets
	// (ntfy-topic, pd-critical), so of the 8 starting points only the one at a-short gives the
	// wanted order: about 1 run in 8. Each pass is a fresh run (with a fresh key, or the repeat is
	// suppressed) that reloads the secrets, so 8 passes miss an unsorted list about once in 1.7e7.
	for i := 0; i < 8; i++ {
		r := s.notify("page", "--dedup-key", fmt.Sprintf("order-%d", i))
		expect(t, r.code == ExitOK, "notify %d: %+v", i, r)
		var names []string
		for _, l := range strings.Split(r.err, "\n") {
			if strings.HasPrefix(l, `warning: secret "`) {
				names = append(names, strings.SplitN(l, `"`, 3)[1])
			}
		}
		expect(t, slices.Equal(names, want), "run %d: warned of %q, want %q", i, names, want)
	}
}

// A real credential (40 bytes) is still replaced in every field, and a short value stored beside it
// changes nothing about that; the warnings name neither the long entry nor its value.
func TestALongRealSecretIsStillRedactedEverywhere(t *testing.T) {
	s, fk := notifySandbox(t)
	s.scaleDeadline()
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
