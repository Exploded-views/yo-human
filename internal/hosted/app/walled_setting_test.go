package app

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

// YH_WALLED_SWARMS names the crews behind the client wall. Written but naming nobody (a
// deployment's unset variable) it stops the start, so that the wall is never taken away silently,
// and serve says how many crews are walled, never which.

// walledEnv is m with YH_WALLED_SWARMS set to val, empty or not.
func walledEnv(m map[string]string, val string) map[string]string {
	m["YH_WALLED_SWARMS"] = val
	return m
}

// saysNobodyIsWalled fails unless line refuses the setting for naming no crew, and says what to do.
func saysNobodyIsWalled(t *testing.T, line string) {
	t.Helper()
	if !strings.Contains(line, "YH_WALLED_SWARMS:") || !strings.Contains(line, "leave the setting out") {
		t.Errorf("%q does not name the variable and say to leave the setting out", line)
	}
	if !strings.Contains(line, "names no crew") && !strings.Contains(line, "set but empty") {
		t.Errorf("%q does not say that it names no crew or is set but empty", line)
	}
	if strings.ContainsRune(line, 0) {
		t.Errorf("%q holds a NUL byte", line)
	}
}

func TestAnEmptyWalledSettingStopsTheStart(t *testing.T) {
	// The quotes are what some container tools pass on for an empty value.
	for _, val := range []string{"", " ", "\t", ",", " , ,", `""`, "''", `" "`, `"",''`} {
		_, err := LoadConfig(Env(lookupOf(walledEnv(required(), val))))
		if err == nil || !strings.HasPrefix(err.Error(), "YH_WALLED_SWARMS:") {
			t.Errorf("%q: err = %v, want a refusal that starts with the variable", val, err)
			continue
		}
		saysNobodyIsWalled(t, err.Error())
	}
}

func TestServeStopsOnAnEmptyWalledSetting(t *testing.T) {
	f := replaceServe(t, nil)
	m := walledEnv(serveEnv(t), "")
	var out, errs bytes.Buffer
	code := Run([]string{"serve"}, Env(lookupOf(m)), &out, &errs)
	if code != ExitConfig || f.calls != 0 {
		t.Errorf("exit %d after %d Serve calls, want exit 78 and no call", code, f.calls)
	}
	saysNobodyIsWalled(t, errs.String())
	if _, err := os.Stat(m["YH_DB_PATH"]); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the database: %v, want no file", err)
	}
}

func TestAWalledSettingThatIsNotSetOrNamesCrews(t *testing.T) {
	for _, c := range []struct {
		name string
		m    map[string]string
		want []string
	}{
		{"not set", required(), nil},
		{"two crews", walledEnv(required(), "client-a, client-b"), []string{"client-a", "client-b"}},
	} {
		cfg, err := LoadConfig(Env(lookupOf(c.m)))
		if err != nil || !slices.Equal(cfg.WalledSwarms, c.want) {
			t.Errorf("%s: WalledSwarms=%q err=%v, want %q", c.name, cfg.WalledSwarms, err, c.want)
		}
	}
	// A list that names a crew and has an empty entry keeps its own refusal.
	_, err := LoadConfig(Env(lookupOf(walledEnv(required(), "client-a,"))))
	if err == nil || err.Error() != "YH_WALLED_SWARMS: must not have an empty entry" {
		t.Errorf("a trailing comma: err = %v, want the empty-entry refusal", err)
	}
}

func TestServeSaysHowManyCrewsAreWalled(t *testing.T) {
	notSet := func(m map[string]string) map[string]string { return m }
	set := func(val string) func(map[string]string) map[string]string {
		return func(m map[string]string) map[string]string { return walledEnv(m, val) }
	}
	for _, c := range []struct {
		name string
		env  func(map[string]string) map[string]string
		line string
	}{
		{"not set", notSet, "yo-human-hosted: serve: walled crews: 0"},
		{"two crews", set("client-a, client-b"), "yo-human-hosted: serve: walled crews: 2"},
		// The bus keeps the walled crews as a set, so a name written twice is one crew.
		{"one crew twice", set("client-a, client-a"), "yo-human-hosted: serve: walled crews: 1"},
	} {
		replaceServe(t, nil)
		var out, errs bytes.Buffer
		if code := Run([]string{"serve"}, Env(lookupOf(c.env(serveEnv(t)))), &out, &errs); code != ExitOK {
			t.Fatalf("%s: exit %d, stderr %q", c.name, code, errs.String())
		}
		lines := strings.Split(errs.String(), "\n")
		if n := len(slices.DeleteFunc(lines, func(l string) bool { return l != c.line })); n != 1 {
			t.Errorf("%s: stderr %q holds the line %q %d times, want once", c.name, errs.String(), c.line, n)
		}
		if all := out.String() + errs.String(); strings.Contains(all, "client-a") || strings.Contains(all, "client-b") {
			t.Errorf("%s: a crew's name is in the output %q", c.name, all)
		}
	}
}
