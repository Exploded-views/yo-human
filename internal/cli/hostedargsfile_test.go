package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// An --args-file outside the working directory and the project says so, names itself rather than
// the body flag, and offers --args-json inline or on stdin; the help states the rule too.
func TestHostedCallArgsFileOutsideSaysWhy(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	outside := write(t, filepath.Join(t.TempDir(), "args.json"), `{"a":1}`)
	r := s.do("", "call", "--hosted", "inbox", "--args-file", outside)
	r.fails(t, "args-file outside", ExitUsage, "--args-file")
	mustContain(t, "problem", r.err, "outside the working directory and the project", "--args-json '<json>'", "--args-json -")
	mustNotContain(t, "problem", r.err, "--body-file", "--body -")
	expect(t, len(b.seen()) == 0, "a refused call reached the bus")

	h := s.do("", "call", "-h")
	expect(t, h.code == ExitOK && strings.Contains(h.out, "--args-file must be inside the working") && strings.Contains(h.out, "directory or the project"), "call -h: %+v", h)
}
