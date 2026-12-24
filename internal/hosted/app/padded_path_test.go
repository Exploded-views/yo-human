package app

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// A database path with quotes round it, or white space at an end, is a mistake in how it was
// written, and would name another file than the one meant. It is refused, never used.

// paddedPaths are paths to refuse, with what the refusal calls the fault. Each holds "zq7", which
// no output may repeat.
var paddedPaths = []struct{ val, fault string }{
	{`'zq7.db'`, "quotes"},
	{`"zq7.db"`, "quotes"},
	{`'zq7.db`, "quote"},
	{`zq7.db'`, "quote"},
	{`"zq7.db`, "quote"},
	{`zq7.db"`, "quote"},
	{" zq7.db", "white space"},
	{"zq7.db ", "white space"},
	{"\tzq7.db", "white space"},
	{"zq7.db\t", "white space"},
	{"zq7.db\n", "white space"},
	{"zq7.db\r\n", "white space"},
	{"\u00a0zq7.db", "white space"},
	{"zq7.db\u3000", "white space"},
}

// orderWords would read as an order to change the setting or the files at once.
var orderWords = regexp.MustCompile(`(?i)\b(move|take)\b`)

// saysPaddedPath fails unless line names the source of the path and the fault, sends a bus that has
// run with such a path to the CHANGELOG for its data, gives no order of its own, and does not
// repeat the path.
func saysPaddedPath(t *testing.T, line, source, fault string) {
	t.Helper()
	for _, want := range []string{source, fault, "if the bus has run with this path before", "odd name", "CHANGELOG"} {
		if !strings.Contains(line, want) {
			t.Errorf("%q does not say %q", line, want)
		}
	}
	if orderWords.MatchString(line) {
		t.Errorf("%q says to move or take: followed first, that can overwrite a database", line)
	}
	if strings.Contains(line, "zq7") {
		t.Errorf("%q repeats the path", line)
	}
}

func TestServeRefusesAPaddedDatabasePathSetting(t *testing.T) {
	for _, c := range paddedPaths {
		t.Run(fmt.Sprintf("%q", c.val), func(t *testing.T) {
			f := replaceServe(t, nil)
			m := serveEnv(t)
			m["YH_DB_PATH"] = c.val
			stillEmpty := inEmptyDir(t)
			var out, errs bytes.Buffer
			code := Run([]string{"serve"}, awayFromTheDefault(t, m), &out, &errs)
			if code != ExitConfig || f.calls != 0 {
				t.Errorf("exit %d after %d Serve calls, want exit 78 and no call", code, f.calls)
			}
			saysPaddedPath(t, out.String()+errs.String(), "YH_DB_PATH", c.fault)
			stillEmpty()
		})
	}
}

func TestAnAdminCommandRefusesAPaddedDatabasePathSetting(t *testing.T) {
	for _, c := range paddedPaths {
		t.Run(fmt.Sprintf("%q", c.val), func(t *testing.T) {
			stillEmpty := inEmptyDir(t)
			env := awayFromTheDefault(t, map[string]string{"YH_DB_PATH": c.val})
			var out, errs bytes.Buffer
			code := Run([]string{"token", "create", "--name", "n1", "--swarm", "c1"}, env, &out, &errs)
			if code != ExitConfig || out.Len() != 0 {
				t.Errorf("exit %d, %d bytes of stdout, want exit 78 and none", code, out.Len())
			}
			saysPaddedPath(t, errs.String(), "YH_DB_PATH", c.fault)
			stillEmpty()
		})
	}
}

func TestAPaddedDatabaseFlagIsRefused(t *testing.T) {
	for _, c := range paddedPaths {
		t.Run(fmt.Sprintf("%q", c.val), func(t *testing.T) {
			stillEmpty := inEmptyDir(t)
			a := newAdmin(t)
			code, out, errs := a.run("token", "create", "--name", "n1", "--swarm", "c1", "--db", c.val)
			if code != ExitUsage || out != "" {
				t.Errorf("exit %d, %d bytes of stdout, want exit 64 and none", code, len(out))
			}
			saysPaddedPath(t, errs, "--db", c.fault)
			stillEmpty()
		})
	}
}

// otherBlanks are white space beyond the space and the tab.
var otherBlanks = []string{"\n", "\r\n", "\u00a0", "\u3000"}

func TestAWalledSettingOfOtherWhiteSpaceStopsTheStart(t *testing.T) {
	for _, val := range otherBlanks {
		_, err := LoadConfig(Env(lookupOf(walledEnv(required(), val))))
		if err == nil || !strings.HasPrefix(err.Error(), "YH_WALLED_SWARMS:") {
			t.Errorf("%q: err = %v, want a refusal that starts with the variable", val, err)
			continue
		}
		saysNobodyIsWalled(t, err.Error())
	}
}

func TestADatabasePathOfOtherWhiteSpaceCountsAsEmpty(t *testing.T) {
	for _, val := range otherBlanks {
		t.Run(fmt.Sprintf("%q", val), func(t *testing.T) {
			stillEmpty := inEmptyDir(t)
			env := awayFromTheDefault(t, map[string]string{"YH_DB_PATH": val})
			create := []string{"token", "create", "--name", "n1", "--swarm", "c1"}
			var out, errs bytes.Buffer
			if code := Run(create, env, &out, &errs); code != ExitConfig || out.Len() != 0 {
				t.Errorf("setting: exit %d, %d bytes of stdout, want exit 78 and none", code, out.Len())
			}
			saysEmptyDatabasePathSetting(t, errs.String())
			code, stdout, stderr := newAdmin(t).run(append(create, "--db", val)...)
			if code != ExitUsage || stdout != "" || !strings.Contains(stderr, "--db is empty") {
				t.Errorf("flag: exit %d, stderr %q, want exit 64 saying --db is empty", code, stderr)
			}
			stillEmpty()
		})
	}
}
