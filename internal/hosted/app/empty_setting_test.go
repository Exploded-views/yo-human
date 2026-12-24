package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A setting that closes something off, written but left empty (a deployment's unset variable),
// stops the start. It never means the open default.

// lookupOf is a LookupEnv over m: a key with an empty value is set.
func lookupOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

// saysEmptySessionTokenSetting fails unless line says the setting is set but empty, and what to write.
func saysEmptySessionTokenSetting(t *testing.T, line string) {
	t.Helper()
	for _, want := range []string{"YH_CREW_SESSION_TOKENS:", "set but empty", "optional", "required"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q does not say %q", line, want)
		}
	}
	if strings.ContainsRune(line, 0) {
		t.Errorf("%q holds a NUL byte", line)
	}
}

func TestAnEmptySessionTokenSettingStopsTheStart(t *testing.T) {
	m := required()
	m["YH_CREW_SESSION_TOKENS"] = ""
	_, err := LoadConfig(Env(lookupOf(m)))
	if err == nil || !strings.HasPrefix(err.Error(), "YH_CREW_SESSION_TOKENS:") {
		t.Fatalf("err = %v, want a refusal that starts with the variable", err)
	}
	saysEmptySessionTokenSetting(t, err.Error())
}

func TestASessionTokenSettingThatIsNotSetOrFilled(t *testing.T) {
	for _, c := range []struct {
		name string
		m    map[string]string
		want bool
	}{
		{"not set", required(), false},
		{"optional", with("YH_CREW_SESSION_TOKENS", "optional"), false},
		{"required", with("YH_CREW_SESSION_TOKENS", "required"), true},
	} {
		cfg, err := LoadConfig(Env(lookupOf(c.m)))
		if err != nil || cfg.CrewSessionTokens != c.want {
			t.Errorf("%s: CrewSessionTokens=%v err=%v, want %v", c.name, cfg.CrewSessionTokens, err, c.want)
		}
	}
}

func TestServeStopsOnAnEmptySessionTokenSetting(t *testing.T) {
	f := replaceServe(t, nil)
	m := serveEnv(t)
	m["YH_CREW_SESSION_TOKENS"] = ""
	var out, errs bytes.Buffer
	code := Run([]string{"serve"}, Env(lookupOf(m)), &out, &errs)
	if code != ExitConfig || f.calls != 0 {
		t.Errorf("exit %d after %d Serve calls, want exit 78 and no call", code, f.calls)
	}
	saysEmptySessionTokenSetting(t, errs.String())
	if _, err := os.Stat(m["YH_DB_PATH"]); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the database: %v, want no file", err)
	}
}

func TestMainReadsAnEmptySettingFromTheRealEnvironment(t *testing.T) {
	f := replaceServe(t, nil)
	m := serveEnv(t)
	for k, v := range m {
		t.Setenv(k, v)
	}
	t.Setenv("YH_CREW_SESSION_TOKENS", "")
	var out, errs bytes.Buffer
	code := Main([]string{"serve"}, &out, &errs)
	if code != ExitConfig || f.calls != 0 {
		t.Errorf("exit %d after %d Serve calls, want exit 78 and no call", code, f.calls)
	}
	saysEmptySessionTokenSetting(t, errs.String())
}

// defaultDBPath is the live bus's database. No test may open it.
const defaultDBPath = "/data/bus.db"

// awayFromTheDefault is Env over m, and stops the test before anything runs if that environment
// would lead to the default database.
func awayFromTheDefault(t *testing.T, m map[string]string) func(string) string {
	t.Helper()
	env := Env(lookupOf(m))
	if dbPath(env, "") == defaultDBPath {
		t.Fatalf("an empty YH_DB_PATH still means %s: nothing was run", defaultDBPath)
	}
	return env
}

// saysEmptyDatabasePathSetting fails unless line says YH_DB_PATH is set but empty.
func saysEmptyDatabasePathSetting(t *testing.T, line string) {
	t.Helper()
	for _, want := range []string{"YH_DB_PATH", "set but empty", "path", "leave the setting out"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q does not say %q", line, want)
		}
	}
	if strings.ContainsRune(line, 0) {
		t.Errorf("%q holds a NUL byte", line)
	}
}

func TestAnEmptyDatabasePathSettingStopsTheStart(t *testing.T) {
	f := replaceServe(t, nil)
	m := serveEnv(t)
	m["YH_DB_PATH"] = ""
	// LoadConfig opens nothing. serve runs only once it has refused, so it cannot open a database.
	_, err := LoadConfig(Env(lookupOf(m)))
	if err == nil || !strings.HasPrefix(err.Error(), "YH_DB_PATH:") {
		t.Fatalf("err = %v, want a refusal that starts with the variable", err)
	}
	saysEmptyDatabasePathSetting(t, err.Error())
	var out, errs bytes.Buffer
	code := Run([]string{"serve"}, Env(lookupOf(m)), &out, &errs)
	if code != ExitConfig || f.calls != 0 {
		t.Errorf("exit %d after %d Serve calls, want exit 78 and no call", code, f.calls)
	}
	saysEmptyDatabasePathSetting(t, errs.String())
}

func TestAnEmptyDatabasePathSettingStopsEveryAdminCommand(t *testing.T) {
	env := awayFromTheDefault(t, map[string]string{"YH_DB_PATH": ""})
	for _, cmd := range databaseCommands {
		t.Run(strings.Join(cmd[:min(2, len(cmd))], " "), func(t *testing.T) {
			var out, errs bytes.Buffer
			code := Run(cmd, env, &out, &errs)
			if code != ExitConfig || out.Len() != 0 {
				t.Errorf("%q: exit %d, %d bytes of stdout, want exit 78 and none", cmd, code, out.Len())
			}
			saysEmptyDatabasePathSetting(t, errs.String())
		})
	}
}

func TestAGivenDatabaseFlagDoesNotUseTheEmptySetting(t *testing.T) {
	env := Env(lookupOf(map[string]string{"YH_DB_PATH": ""}))
	path := newAdmin(t).path // every command below names it with --db, so the setting is not used
	for _, cmd := range [][]string{
		{"token", "create", "--name", "n1", "--swarm", "c1", "--db", path},
		{"registry", "list", "--db", path},
		{"check", "--db", path},
	} {
		var out, errs bytes.Buffer
		if code := Run(cmd, env, &out, &errs); code != ExitOK {
			t.Errorf("%q: exit %d, stderr %q, want exit 0", cmd[:2], code, errs.String())
		}
	}
}

func TestAnUnsetDatabasePathSettingKeepsTheDefault(t *testing.T) {
	m := required()
	delete(m, "YH_DB_PATH")
	cfg, err := LoadConfig(Env(lookupOf(m)))
	if err != nil || cfg.DBPath != defaultDBPath {
		t.Errorf("DBPath=%q err=%v, want %s", cfg.DBPath, err, defaultDBPath)
	}
}

// blankPaths are database paths that hold nothing but white space and quote characters.
var blankPaths = []string{" ", "\t", `""`, "''", `" "`}

// inEmptyDir runs the rest of the test in a new 0700 folder and returns a check that it is still
// empty: a blank path taken as a file name would make its database there.
func inEmptyDir(t *testing.T) (stillEmpty func()) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "work")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return func() {
		t.Helper()
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 0 {
			t.Errorf("the working folder holds %d files, err %v, want none", len(files), err)
		}
	}
}

func TestABlankDatabasePathSettingCountsAsEmpty(t *testing.T) {
	for _, val := range blankPaths {
		t.Run(fmt.Sprintf("%q", val), func(t *testing.T) {
			stillEmpty := inEmptyDir(t)
			m := required()
			m["YH_DB_PATH"] = val
			env := awayFromTheDefault(t, m)
			_, err := LoadConfig(env)
			if err == nil || !strings.HasPrefix(err.Error(), "YH_DB_PATH:") {
				t.Errorf("err = %v, want a refusal that starts with the variable", err)
			}
			var out, errs bytes.Buffer
			code := Run([]string{"token", "create", "--name", "n1", "--swarm", "c1"}, env, &out, &errs)
			if code != ExitConfig || out.Len() != 0 {
				t.Errorf("token create: exit %d, %d bytes of stdout, want exit 78 and none", code, out.Len())
			}
			saysEmptyDatabasePathSetting(t, errs.String())
			stillEmpty()
		})
	}
}

func TestABlankDatabaseFlagCountsAsEmpty(t *testing.T) {
	for _, val := range blankPaths {
		t.Run(fmt.Sprintf("%q", val), func(t *testing.T) {
			stillEmpty := inEmptyDir(t)
			a := newAdmin(t)
			code, out, errs := a.run("token", "create", "--name", "n1", "--swarm", "c1", "--db", val)
			if code != ExitUsage || out != "" || !strings.Contains(errs, "--db is empty") {
				t.Errorf("exit %d, %d bytes of stdout, stderr %q, want exit 64 saying --db is empty", code, len(out), errs)
			}
			stillEmpty()
			if _, err := os.Stat(a.path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the environment's database: %v, want no file", err)
			}
		})
	}
}

func TestAPathThatMerelyHoldsABlankOrAQuoteWorks(t *testing.T) {
	create := []string{"token", "create", "--name", "n1", "--swarm", "c1"}
	bySetting := filepath.Join(t.TempDir(), `bus data's "own"`, "bus.db")
	byFlag := filepath.Join(t.TempDir(), `bus data's "own"`, "bus.db")
	for path, c := range map[string]struct {
		setting string
		args    []string
	}{
		bySetting: {bySetting, create},
		byFlag:    {newAdmin(t).path, append(slices.Clone(create), "--db", byFlag)},
	} {
		var out, errs bytes.Buffer
		if code := Run(c.args, Env(lookupOf(map[string]string{"YH_DB_PATH": c.setting})), &out, &errs); code != ExitOK {
			t.Errorf("exit %d, stderr %q, want exit 0", code, errs.String())
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("stat of the database: %v, want the file", err)
		}
	}
}

// newDatabaseLine is what a command says when it made the database it opened.
func newDatabaseLine(command string) string {
	return "yo-human-hosted: " + command + ": no database was there: made a new, empty one"
}

// onlyNewDatabase reports whether errs is empty, or holds command's new-database line and nothing
// else. It accepts nothing, so it does not hold that the line is said:
// TestACreatingCommandSaysOnceThatItMadeANewDatabase holds that it comes exactly once.
func onlyNewDatabase(errs, command string) bool {
	return errs == "" || errs == newDatabaseLine(command)+"\n"
}

// timesSaid counts the lines of text that are exactly line.
func timesSaid(text, line string) int {
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if l == line {
			n++
		}
	}
	return n
}

func TestServeSaysOnceThatItMadeANewDatabase(t *testing.T) {
	replaceServe(t, nil)
	m := serveEnv(t)
	for start, want := range []int{1, 0} {
		var out, errs bytes.Buffer
		if code := Run([]string{"serve"}, Env(lookupOf(m)), &out, &errs); code != ExitOK {
			t.Fatalf("start %d: exit %d, stderr %q", start+1, code, errs.String())
		}
		if n := timesSaid(errs.String(), newDatabaseLine("serve")); n != want {
			t.Errorf("start %d: stderr %q says it made a database %d times, want %d", start+1, errs.String(), n, want)
		}
		if all := out.String() + errs.String(); strings.Contains(all, filepath.Dir(m["YH_DB_PATH"])) {
			t.Errorf("start %d: the output %q names the path", start+1, all)
		}
	}
}

func TestACreatingCommandSaysOnceThatItMadeANewDatabase(t *testing.T) {
	for _, c := range []struct {
		command       string
		first, second []string
	}{
		{"token create", []string{"token", "create", "--name", "n1", "--swarm", "c1"},
			[]string{"token", "create", "--name", "n2", "--swarm", "c1"}},
		{"token create-desk-starter", []string{"token", "create-desk-starter", "--name", "mac"},
			[]string{"token", "create-desk-starter", "--name", "pc"}},
		{"token create-duet", []string{"token", "create-duet", "--name", "portal"},
			[]string{"token", "create-duet", "--name", "portal", "--replace"}},
		{"registry set", []string{"registry", "set", "--crew", "c1", "--session", "s1", "--prefix", "ps1", "--role", "member"},
			[]string{"registry", "set", "--crew", "c1", "--session", "s1", "--prefix", "ps1", "--role", "lead"}},
	} {
		t.Run(c.command, func(t *testing.T) {
			a := newAdmin(t)
			code, out, errs := a.run(c.first...)
			if code != ExitOK || errs != newDatabaseLine(c.command)+"\n" {
				t.Errorf("on a missing file: exit %d, stderr %q, want exit 0 and the one line", code, errs)
			}
			if out != "" && (!tokenRE.MatchString(out) || strings.Count(out, "\n") != 1) {
				t.Errorf("stdout holds %d bytes that are not the token alone", len(out))
			}
			if code, _, errs := a.run(c.second...); code != ExitOK || errs != "" {
				t.Errorf("on the file it made: exit %d, stderr %q, want exit 0 and nothing", code, errs)
			}
		})
	}
}

func TestAListingOfAMissingDatabaseStillRefuses(t *testing.T) {
	a := newAdmin(t)
	code, out, errs := a.run("token", "list")
	if code != ExitFailed || out != "" || !strings.Contains(errs, "nothing was created") || strings.Contains(errs, "made a new") {
		t.Errorf("exit %d, stderr %q, want today's refusal", code, errs)
	}
	if _, err := os.Stat(a.path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the database: %v, want no file", err)
	}
}

func TestAnyOtherEmptySettingMeansNotSet(t *testing.T) {
	m := required()
	m["YH_NUDGE_LEVEL"], m["YH_BARK_URL"] = "", ""
	cfg, err := LoadConfig(Env(lookupOf(m)))
	if err != nil || cfg.NudgeLevel != "active" || cfg.BarkURL != "" {
		t.Errorf("NudgeLevel=%q BarkURL set=%v err=%v, want the defaults", cfg.NudgeLevel, cfg.BarkURL != "", err)
	}
}
