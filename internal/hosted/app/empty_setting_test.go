package app

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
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

func TestAnyOtherEmptySettingMeansNotSet(t *testing.T) {
	m := required()
	m["YH_NUDGE_LEVEL"], m["YH_BARK_URL"] = "", ""
	cfg, err := LoadConfig(Env(lookupOf(m)))
	if err != nil || cfg.NudgeLevel != "active" || cfg.BarkURL != "" {
		t.Errorf("NudgeLevel=%q BarkURL set=%v err=%v, want the defaults", cfg.NudgeLevel, cfg.BarkURL != "", err)
	}
}
