package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// confirmConfigBody is notifyConfigBody with confirm: true on the page level.
var confirmConfigBody = strings.Replace(notifyConfigBody,
	"    use_when: \"production is down\"\n",
	"    use_when: \"production is down\"\n    confirm: true\n", 1)

// confirmSandbox is a notify sandbox whose page level needs --confirm page.
func confirmSandbox(t *testing.T) (*sandbox, fakeSet) {
	t.Helper()
	s, fk := notifySandbox(t)
	write(t, s.userConfig(), confirmConfigBody)
	return s, fk
}

// sentNothing fails the test when any fake received a send or the queue holds an entry.
func sentNothing(t *testing.T, s *sandbox, fk fakeSet, label string) {
	t.Helper()
	for name, f := range fk {
		expect(t, len(f.Sent) == 0, "%s: %s got %d sends; want none", label, name, len(f.Sent))
	}
	expect(t, s.entries("queue") == 0, "%s: %d entries in the queue; want none", label, s.entries("queue"))
}

func TestAConfirmLevelNeedsConfirm(t *testing.T) {
	s, fk := confirmSandbox(t)
	r := s.notify("page")
	r.fails(t, "page without --confirm", ExitUsage, `level "page" needs --confirm page`)
	mustContain(t, "stderr", r.err,
		"--confirm repeating the level name, for a level the human marked confirm: true",
		"add --confirm page if this really is a page, or choose a quieter level")
	sentNothing(t, s, fk, "page without --confirm")
}

func TestAConfirmLevelRefusesAWrongConfirm(t *testing.T) {
	s, fk := confirmSandbox(t)
	r := s.notify("page", "--confirm", "note")
	r.fails(t, "page with a wrong --confirm", ExitUsage, `--confirm "note" does not match --level "page"`)
	r = s.notify("page", "--confirm", "Page")
	r.fails(t, "page with a --confirm differing in case", ExitUsage, `--confirm "Page" does not match --level "page"`)
	sentNothing(t, s, fk, "page with a wrong --confirm")
}

func TestAConfirmLevelSendsWithTheRightConfirm(t *testing.T) {
	s, fk := confirmSandbox(t)
	r := s.notify("page", "--confirm", "page")
	expect(t, r.code == ExitOK && r.err == "" && strings.HasPrefix(r.out, "RESULT delivered "), "page --confirm page: %+v; want exit 0, RESULT delivered", r)
	expect(t, len(fk["pager"].Sent) == 1 && fk["pager"].Sent[0].Level == "page", "pager got %+v; want one page-level send", fk["pager"].Sent)
}

func TestConfirmOnAPlainLevelMustMatch(t *testing.T) {
	s, fk := confirmSandbox(t)
	r := s.notify("note", "--confirm", "note")
	expect(t, r.code == ExitOK && r.err == "", "note --confirm note: %+v; want exit 0", r)
	expect(t, len(fk["phone"].Sent) == 1, "phone got %d sends; want 1", len(fk["phone"].Sent))
	sends := len(fk["phone"].Sent)
	queued := s.entries("queue")
	r = s.notify("note", "--confirm", "page")
	r.fails(t, "note with a different --confirm", ExitUsage, `--confirm "page" does not match --level "note"`)
	expect(t, len(fk["phone"].Sent) == sends && len(fk["pager"].Sent) == 0 && s.entries("queue") == queued,
		"a refused --confirm sent or queued something: phone %d, pager %d, queue %d", len(fk["phone"].Sent), len(fk["pager"].Sent), s.entries("queue"))
}

func TestThePageShimIsExemptFromConfirm(t *testing.T) {
	s, fk := confirmSandbox(t)
	write(t, s.userConfig(), confirmConfigBody+shimBlock)
	t.Setenv("YO_HUMAN_AGENT", "")
	r := s.do("", "page", "db down", "details", "key1")
	expect(t, r.code == ExitOK && r.err == "" && strings.HasPrefix(r.out, "RESULT delivered "), "page shim on a confirm level: %+v; want exit 0, RESULT delivered", r)
	expect(t, len(fk["pager"].Sent) == 1 && fk["pager"].Sent[0].Level == "page", "pager got %+v; want the page-level send", fk["pager"].Sent)
}

func TestLevelsShowConfirm(t *testing.T) {
	s, _ := confirmSandbox(t)
	r := s.do("", "levels", "--json")
	var obj struct{ Levels []map[string]any }
	err := json.Unmarshal([]byte(r.out), &obj)
	expect(t, err == nil && r.code == ExitOK && len(obj.Levels) == 3, "levels --json: code=%d out=%q (%v)", r.code, r.out, err)
	for _, l := range obj.Levels {
		got, has := l["confirm"]
		want := l["name"] == "page"
		expect(t, has && got == want, "level %v: confirm = %v (present %v); want %v", l["name"], got, has, want)
	}

	text := s.do("", "levels")
	expect(t, text.code == ExitOK, "levels: %+v", text)
	mustContain(t, "levels text", text.out,
		"page (ask required, quiet hours send, needs --confirm): production is down")
	for _, line := range strings.Split(text.out, "\n") {
		if !strings.HasPrefix(line, "page ") {
			mustNotContain(t, "line "+line, line, "needs --confirm")
		}
	}
	mustContain(t, "levels text", text.out, "note (ask optional, quiet hours send): FYI only")
}

func TestConfirmFlagIsInTheUsage(t *testing.T) {
	s, _ := confirmSandbox(t)
	// An unknown flag is refused with the usage as its valid: line.
	r := s.do("", "notify", "--level", "page", "--title", "t", "--bogus", "x")
	expect(t, r.code == ExitUsage, "notify with an unknown flag: %+v; want exit 64", r)
	mustContain(t, "stderr", r.err, "--level <name> [--confirm <level>]")
	mustContain(t, "notifyUsage", notifyUsage, "--level <name> [--confirm <level>]")
}
