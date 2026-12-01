package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// An --as that is given and empty is refused; an absent --as still falls back to the environment.
func TestAnEmptyAsIsRefused(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	t.Setenv("YH_BUS_SESSION", "envsession")

	s.do("", "send", "--hosted", "--as", "", "--kind", "info", "--body", "x").fails(t, "send --as empty", ExitUsage, "--as is empty")
	s.do("", "inbox", "--hosted", "--as", "").fails(t, "inbox --as empty", ExitUsage, "--as is empty")
	expect(t, len(b.seen()) == 0, "a refused call reached the bus: %+v", b.seen())

	s.do("", "send", "--hosted", "--kind", "info", "--body", "x").okLine(t, "send, --as absent")
	s.do("", "inbox", "--hosted").okLine(t, "inbox, --as absent")
	got := b.seen()
	if len(got) != 2 {
		t.Fatalf("the bus saw %d calls, want 2", len(got))
	}
	expect(t, got[0].tool == "send" && got[0].args["writer"] == "envsession", "send call = %s %v, want writer envsession", got[0].tool, got[0].args)
	expect(t, got[1].tool == "inbox" && got[1].args["reader"] == "envsession", "inbox call = %s %v, want reader envsession", got[1].tool, got[1].args)
}

// --kinds elements are trimmed, and an empty element is refused before the bus is reached.
func TestInboxKindsAreTrimmed(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)

	s.do("", "inbox", "--hosted", "--as", "me", "--kinds", "task, ask").okLine(t, "kinds with a space")
	c := b.one(t)
	expect(t, reflect.DeepEqual(c.args["kinds"], []any{"task", "ask"}), "kinds = %#v, want [task ask]", c.args["kinds"])

	for _, bad := range []string{"task,,ask", "task, "} {
		s.do("", "inbox", "--hosted", "--as", "me", "--kinds", bad).fails(t, "kinds "+bad, ExitUsage, "--kinds has an empty kind")
	}
	expect(t, len(b.seen()) == 1, "a refused inbox reached the bus: %d calls", len(b.seen()))
}

// fixLine is the text of the "fix:" line of a problem on stderr.
func fixLine(stderr string) string {
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "fix: ") {
			return l
		}
	}
	return ""
}

// Every refusal of a file flag names that flag, not --body-file, and its fix offers its own flag's
// stdin form.
func TestEveryFileRefusalNamesItsOwnFlags(t *testing.T) {
	rows := []struct {
		name, text, file string
		textVal          string
		noun             string // the noun a stdin refusal uses
		verb             []string
		notBody          bool // stderr must not name --body-file
		notBodyAtAll     bool // stderr must not name --body
	}{
		{"body", "--body", "--body-file", "x", "body", []string{"send", "--hosted", "--as", "me", "--kind", "info"}, false, false},
		{"detail", "--detail", "--detail-file", "x", "detail", []string{"send", "--hosted", "--as", "me", "--kind", "info"}, true, false},
		{"args", "--args-json", "--args-file", "{}", "JSON", []string{"call", "--hosted", "inbox"}, true, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			b := newFakeBus(t, structured(`{"v":1}`))
			s := crewSandbox(t, b)
			cwd, _ := os.Getwd()
			write(t, filepath.Join(cwd, "real.txt"), "{}")
			if err := os.Mkdir(filepath.Join(cwd, "adir"), 0o700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(cwd, "big.txt"), strings.Repeat("x", maxBodyBytes+1))
			outside := write(t, filepath.Join(t.TempDir(), "outside.txt"), "{}")
			run := func(more ...string) result {
				return s.do("", append(append([]string{}, row.verb...), more...)...)
			}
			check := func(label string, r result) {
				t.Helper()
				if row.notBody {
					mustNotContain(t, label+" stderr", r.err, "--body-file")
				}
				if row.notBodyAtAll {
					mustNotContain(t, label+" stderr", r.err, "--body")
				}
			}

			r := run(row.text, row.textVal, row.file, "real.txt")
			r.fails(t, "both given", ExitUsage, row.text+" and "+row.file+" were both given")
			check("both given", r)

			r = run(row.file, "missing.txt")
			r.fails(t, "missing", ExitUsage, row.file+" missing.txt cannot be opened")
			check("missing", r)

			r = run(row.file, "adir")
			r.fails(t, "directory", ExitUsage, row.file+" adir is not a regular file")
			mustContain(t, "directory fix", fixLine(r.err), row.text+" -")
			check("directory", r)

			r = run(row.file, outside)
			r.fails(t, "outside", ExitUsage, row.file)
			fix := fixLine(r.err)
			expect(t, fix != "" && strings.Contains(fix, row.text+" -"), "outside fix = %q, want a fix line naming %q", fix, row.text+" -")
			check("outside", r)

			r = run(row.file, "big.txt")
			r.fails(t, "over the cap", ExitUsage, row.file)
			check("over the cap", r)
			const tooLongFix = "fix: shorten it, or link to the full text"
			expect(t, fixLine(r.err) == tooLongFix, "over the cap fix = %q, want %q", fixLine(r.err), tooLongFix)

			protectedFile := write(t, s.userConfig(), userConfigBody)
			r = run(row.file, protectedFile)
			r.fails(t, "protected", ExitUsage, row.file+" ")
			mustContain(t, "protected stderr", r.err, "is in the user config directory")
			mustContain(t, "protected fix", fixLine(r.err), row.text)
			check("protected", r)

			over := strings.Repeat("x", maxBodyBytes+1)
			r = s.do(over, append(append([]string{}, row.verb...), row.text, "-")...)
			r.fails(t, "stdin over the cap", ExitUsage, "the "+row.noun+" on stdin is too long")
			expect(t, fixLine(r.err) == tooLongFix, "stdin fix = %q, want %q", fixLine(r.err), tooLongFix)
			check("stdin over the cap", r)

			r = run(row.text, over)
			r.fails(t, "inline over the cap", ExitUsage, row.text+" is too long")
			expect(t, fixLine(r.err) == tooLongFix, "inline fix = %q, want %q", fixLine(r.err), tooLongFix)
			check("inline over the cap", r)

			expect(t, len(b.seen()) == 0, "a refused call reached the bus: %+v", b.seen())
		})
	}
}
