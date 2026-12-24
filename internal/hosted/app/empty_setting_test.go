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

func TestAnyOtherEmptySettingMeansNotSet(t *testing.T) {
	m := required()
	m["YH_NUDGE_LEVEL"], m["YH_BARK_URL"] = "", ""
	cfg, err := LoadConfig(Env(lookupOf(m)))
	if err != nil || cfg.NudgeLevel != "active" || cfg.BarkURL != "" {
		t.Errorf("NudgeLevel=%q BarkURL set=%v err=%v, want the defaults", cfg.NudgeLevel, cfg.BarkURL != "", err)
	}
}
