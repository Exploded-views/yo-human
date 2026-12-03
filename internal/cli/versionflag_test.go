package cli

import "testing"

// `yo-human --version` as the first word is exactly `yo-human version`.
func TestVersionFlagIsTheVersionCommand(t *testing.T) {
	s := newSandbox(t)
	want := s.do("", "version")
	got := s.do("", "--version")
	expect(t, want.code == ExitOK && want.out != "", "version: %+v", want)
	expect(t, got.code == ExitOK && got.out == want.out && got.err == want.err, "--version: %+v; want the output of version, %+v", got, want)
}

func TestVersionFlagJSONMatchesVersionJSON(t *testing.T) {
	s := newSandbox(t)
	want := s.do("", "version", "--json")
	got := s.do("", "--version", "--json")
	expect(t, want.code == ExitOK && want.out != "", "version --json: %+v", want)
	expect(t, got.code == ExitOK && got.out == want.out && got.err == want.err, "--version --json: %+v; want %+v", got, want)
}

func TestVersionFlagNeedsNoHome(t *testing.T) {
	for _, home := range []string{"", "relative/home"} {
		s := newSandbox(t)
		want := s.do("", "version")
		t.Setenv("HOME", home)
		got := s.do("", "--version")
		expect(t, got.code == ExitOK && got.out == want.out, "HOME=%q --version: %+v; want %+v", home, got, want)
	}
}

// Only the first word is the flag, and -v and -version stay unknown.
func TestVersionFlagOnlyFirst(t *testing.T) {
	s := newSandbox(t)
	for _, args := range [][]string{{"-v"}, {"-version"}} {
		r := s.do("", args...)
		expect(t, r.code == ExitUsage, "%v: %+v; want a usage error", args, r)
	}
}
