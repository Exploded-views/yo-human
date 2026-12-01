package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// asRunner makes the perf tool believe it runs on goos for the length of the test.
func asRunner(t *testing.T, goos string) {
	t.Helper()
	old := runnerGOOS
	runnerGOOS = goos
	t.Cleanup(func() { runnerGOOS = old })
}

func dur(ms float64) time.Duration { return time.Duration(ms * float64(time.Millisecond)) }

// withOverlay is a p95 budget of 10 ms for x (20 ms in CI) with a linux overlay of 5 ms.
func withOverlay() Budgets {
	return Budgets{
		Runs: 20, CIHeadroom: 2.0,
		Budgets: map[string]Budget{"x": {P95Ms: 10}},
		Runners: map[string]Runner{"linux": {Budgets: map[string]Budget{"x": {P95Ms: 5}}}},
	}
}

func checkX(b Budgets, ms float64, ci bool) []Violation {
	return Check(map[string][]time.Duration{"x": {dur(ms)}}, b, ci)
}

func TestOverlayIsAnAbsoluteCeilingInCIOnItsRunner(t *testing.T) {
	asRunner(t, "linux")
	b := withOverlay()
	if vs := checkX(b, 5, true); len(vs) != 0 {
		t.Errorf("linux CI, 5ms vs overlay 5ms: got %v, want none", vs)
	}
	vs := checkX(b, 6, true)
	if len(vs) != 1 || vs[0].String() != "x: p95 6.0ms > budget 5.0ms (runner overlay linux, no CI headroom)" {
		t.Errorf("linux CI, 6ms vs overlay 5ms (default x headroom is 20ms): got %v", vs)
	}
	if OverBudget("x", []time.Duration{dur(6)}, b, true) != true || OverBudget("x", []time.Duration{dur(5)}, b, true) {
		t.Error("OverBudget (the re-measure trigger) does not use the overlay")
	}
}

func TestNoOverlayEntryMeansDefaultTimesHeadroom(t *testing.T) {
	asRunner(t, "darwin")
	b := withOverlay()
	if vs := checkX(b, 20, true); len(vs) != 0 {
		t.Errorf("darwin CI, 20ms vs 10ms x 2.0: got %v, want none", vs)
	}
	vs := checkX(b, 21, true)
	if len(vs) != 1 || vs[0].String() != "x: p95 21.0ms > budget 20.0ms (10ms x 2.0 CI headroom)" {
		t.Errorf("darwin CI, 21ms: got %v, want the headroom message", vs)
	}
}

func TestOverlayIsIgnoredOutsideCI(t *testing.T) {
	asRunner(t, "linux")
	b := withOverlay()
	if vs := checkX(b, 10, false); len(vs) != 0 {
		t.Errorf("linux local, 10ms vs default 10ms: got %v, want none", vs)
	}
	vs := checkX(b, 11, false)
	if len(vs) != 1 || vs[0].String() != "x: p95 11.0ms > budget 10.0ms" {
		t.Errorf("linux local, 11ms: got %v, want the plain default message", vs)
	}
}

func TestAScenarioWithoutAnOverlayEntryKeepsTheHeadroom(t *testing.T) {
	asRunner(t, "linux")
	b := withOverlay()
	b.Budgets["y"] = Budget{P95Ms: 10}
	vs := Check(map[string][]time.Duration{"x": {dur(1)}, "y": {dur(20)}}, b, true)
	if len(vs) != 0 {
		t.Errorf("linux CI, y 20ms vs 10ms x 2.0 with no overlay for y: got %v, want none", vs)
	}
}

func TestRunPrintsTheOverlayBudgetAndRemeasuresOnAMiss(t *testing.T) {
	asRunner(t, "linux")
	stubPause(t, nil)
	body := `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}, "runners": {"linux": {"budgets": {"x": {"p95_ms": 5}}}}}`
	calls := 0
	measureX := func(Scenario, int) ([]time.Duration, error) { calls++; return []time.Duration{dur(8)}, nil }
	var out, errb strings.Builder
	code := runWith([]string{"--budgets", writeBudgets(t, body)}, &out, &errb, []Scenario{{Name: "x"}}, true, measureX)
	if code != 1 || calls != 2 || !strings.Contains(out.String(), "x: p95 8.0ms, budget 5ms (ci=true)") {
		t.Errorf("exit %d after %d measurements, stdout %q; want 1 after 2 (one re-measure) naming budget 5ms", code, calls, out.String())
	}
}

// The ubuntu CI medians (and p95s) the overlay is built from, in ms, and what a 2x shift does.
func TestATwoTimesShiftOfEachLinuxMedianFailsExceptUnderTheFloor(t *testing.T) {
	asRunner(t, "linux")
	b, err := ReadBudgets("../../perf-budgets.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name       string
		ubuntu     float64
		overlay    int
		doubleFail bool // false: 2x stays under the 5 ms floor, a documented gap
	}{
		{"version-startup", 2.0, 5, false},
		{"levels", 3.3, 5, true},
		{"status", 3.4, 5, true},
		{"notify-usage-error", 1.9, 5, false},
		{"notify-held-local", 5.3, 8, true},
		{"notify-suppressed", 5.4, 8, true},
		{"hosted-post", 0.7, 5, false},
		{"hosted-revise", 0.9, 5, false},
		{"hosted-answers-wake", 1.1, 5, false},
		{"hosted-nudge-tick", 0.9, 5, false},
		{"hosted-selfcheck", 19.9, 28, true},
	} {
		if got := b.Runners["linux"].Budgets[c.name].Ms(); got != c.overlay {
			t.Errorf("%s: linux overlay = %dms, want %dms", c.name, got, c.overlay)
		}
		if vs := failuresAt(b, c.name, c.ubuntu); len(vs) != 0 {
			t.Errorf("%s: today's ubuntu value %.1fms fails: %v", c.name, c.ubuntu, vs)
		}
		if vs := failuresAt(b, c.name, 2*c.ubuntu); (len(vs) == 1) != c.doubleFail {
			t.Errorf("%s: a 2x shift (%.1fms) gave %v, want it to fail: %t", c.name, 2*c.ubuntu, vs, c.doubleFail)
		}
	}
}

func TestOnlyLinuxHasAnOverlay(t *testing.T) {
	b, err := ReadBudgets("../../perf-budgets.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Runners["linux"].Budgets) != 11 || len(b.Runners) != 1 {
		t.Errorf("runners = %+v, want exactly the 11 linux entries and no darwin one", b.Runners)
	}
}

// failuresAt is the violations of one scenario whose 31 samples are all ms, judged in CI.
func failuresAt(b Budgets, name string, ms float64) []Violation {
	s := make([]time.Duration, 31)
	for i := range s {
		s[i] = dur(ms)
	}
	var out []Violation
	for _, v := range Check(map[string][]time.Duration{name: s}, b, true) {
		if v.Scenario == name {
			out = append(out, v)
		}
	}
	return out
}

func TestReadBudgetsRefusesABadOverlay(t *testing.T) {
	const head = `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}, "m": {"median_ms": 25}}, "runners": {"linux": {"budgets": `
	for name, c := range map[string]struct{ overlay, want string }{
		"median for a p95 scenario": {`{"x": {"median_ms": 5}}`, "x"},
		"p95 for a median scenario": {`{"m": {"p95_ms": 5}}`, "m"},
		"both statistics":           {`{"x": {"p95_ms": 5, "median_ms": 5}}`, "x"},
		"zero":                      {`{"x": {"p95_ms": 0}}`, "x"},
		"negative":                  {`{"x": {"p95_ms": -5}}`, "x"},
		"unknown scenario":          {`{"nope": {"p95_ms": 5}}`, "nope"},
	} {
		_, err := ReadBudgets(writeBudgets(t, head+c.overlay+`}}}`))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "linux") {
			t.Errorf("%s: err %v, want one naming linux and %s", name, err, c.want)
		}
	}
	b, err := ReadBudgets(writeBudgets(t, head+`{"x": {"p95_ms": 5}, "m": {"median_ms": 20}}}}}`))
	if err != nil || b.Runners["linux"].Budgets["x"].P95Ms != 5 || b.Runners["linux"].Budgets["m"].MedianMs != 20 {
		t.Errorf("a good overlay: %+v, %v; want it read", b.Runners, err)
	}
}

// The base rule.

func overlayed(headroom float64, linux map[string]Budget) Budgets {
	b := Budgets{
		Runs: 20, CIHeadroom: headroom,
		Budgets: map[string]Budget{"a": {P95Ms: 10}, "b": {MedianMs: 25}},
	}
	if linux != nil {
		b.Runners = map[string]Runner{"linux": {Budgets: linux}}
	}
	return b
}

var (
	newLinux = map[string]Budget{"a": {P95Ms: 5}, "b": {MedianMs: 28}}
	// fromBase is the base's effective CI ceiling (default x 2.0): a 20, b 50.
	linuxApproval = RunnerApproval{
		Runner: "linux", Item: "perf per runner ok", OwnerWords: "2 ok and ok", Date: "2026-12-01",
		Scenarios: map[string]RunnerApproved{"a": {FromMs: 20, BudgetMs: 5}, "b": {FromMs: 50, BudgetMs: 28}},
	}
)

func runnerViolations(vs []Violation) []string {
	var out []string
	for _, v := range vs {
		out = append(out, v.String())
	}
	return out
}

func TestANewOverlayNeedsTheOwnersApproval(t *testing.T) {
	cur, base := overlayed(2.0, newLinux), overlayed(2.0, nil)
	vs := CheckBaseRunners(cur, base, nil)
	if len(vs) != 2 || vs[0].Scenario != "runners.linux.a" || vs[1].Scenario != "runners.linux.b" ||
		!strings.Contains(vs[0].Message, "runner overlay added") {
		t.Errorf("no approval: got %v, want a refusal for each of a and b", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{linuxApproval}); len(vs) != 0 {
		t.Errorf("the exact approval: got %v, want none", runnerViolations(vs))
	}
}

func TestOnlyTheExactApprovalAllowsANewOverlay(t *testing.T) {
	with := func(f func(*RunnerApproval)) RunnerApproval {
		a := linuxApproval
		a.Scenarios = map[string]RunnerApproved{}
		for k, v := range linuxApproval.Scenarios {
			a.Scenarios[k] = v
		}
		f(&a)
		return a
	}
	for name, a := range map[string]RunnerApproval{
		"another runner":    with(func(a *RunnerApproval) { a.Runner = "darwin" }),
		"another budget":    with(func(a *RunnerApproval) { a.Scenarios["a"] = RunnerApproved{FromMs: 20, BudgetMs: 6} }),
		"another from_ms":   with(func(a *RunnerApproval) { a.Scenarios["a"] = RunnerApproved{FromMs: 10, BudgetMs: 5} }),
		"a scenario absent": with(func(a *RunnerApproval) { delete(a.Scenarios, "b") }),
		"another scenario":  with(func(a *RunnerApproval) { a.Scenarios["c"] = a.Scenarios["b"]; delete(a.Scenarios, "b") }),
		"no words":          with(func(a *RunnerApproval) { a.OwnerWords = "" }),
		"blank words":       with(func(a *RunnerApproval) { a.OwnerWords = "  " }),
		"no item":           with(func(a *RunnerApproval) { a.Item = "" }),
		"no date":           with(func(a *RunnerApproval) { a.Date = "" }),
		"malformed date":    with(func(a *RunnerApproval) { a.Date = "yesterday" }),
	} {
		vs := CheckBaseRunners(overlayed(2.0, newLinux), overlayed(2.0, nil), []RunnerApproval{a})
		if len(vs) == 0 {
			t.Errorf("%s: got none, want the unapproved scenario(s) refused", name)
		}
	}
}

func TestFromMsIsTheBasesEffectiveCICeiling(t *testing.T) {
	cur, base := overlayed(3.0, newLinux), overlayed(3.0, nil)
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{linuxApproval}); len(vs) != 2 {
		t.Errorf("headroom 3.0, approval from 20 and 50: got %v, want both refused (ceilings are 30 and 75)", runnerViolations(vs))
	}
	ap := linuxApproval
	ap.Scenarios = map[string]RunnerApproved{"a": {FromMs: 30, BudgetMs: 5}, "b": {FromMs: 75, BudgetMs: 28}}
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{ap}); len(vs) != 0 {
		t.Errorf("headroom 3.0, approval from 30 and 75: got %v, want none", runnerViolations(vs))
	}
}

func TestAnotherRunnerNeedsItsOwnApproval(t *testing.T) {
	base := overlayed(2.0, newLinux)
	cur := overlayed(2.0, newLinux)
	cur.Runners["darwin"] = Runner{Budgets: map[string]Budget{"a": {P95Ms: 15}}}
	vs := CheckBaseRunners(cur, base, []RunnerApproval{linuxApproval})
	if len(vs) != 1 || vs[0].Scenario != "runners.darwin.a" {
		t.Errorf("a new darwin overlay with only the linux approval: got %v", runnerViolations(vs))
	}
}

func TestARaisedOverlayFailsEvenWithAnApproval(t *testing.T) {
	base := overlayed(2.0, newLinux)
	cur := overlayed(2.0, map[string]Budget{"a": {P95Ms: 6}, "b": {MedianMs: 28}})
	vs := CheckBaseRunners(cur, base, []RunnerApproval{linuxApproval})
	if len(vs) != 1 || vs[0].String() != "runners.linux.a: runner budget raised 5ms → 6ms" {
		t.Errorf("got %v, want the raise refused", runnerViolations(vs))
	}
}

func TestARemovedOverlayFails(t *testing.T) {
	base := overlayed(2.0, newLinux)
	one := overlayed(2.0, map[string]Budget{"a": {P95Ms: 5}})
	vs := CheckBaseRunners(one, base, []RunnerApproval{linuxApproval})
	if len(vs) != 1 || vs[0].String() != "runners.linux.b: runner budget removed" {
		t.Errorf("one scenario dropped: got %v", runnerViolations(vs))
	}
	vs = CheckBaseRunners(overlayed(2.0, nil), base, nil)
	if len(vs) != 2 || !strings.Contains(vs[0].Message, "removed") {
		t.Errorf("the whole runner dropped: got %v, want both scenarios refused", runnerViolations(vs))
	}
}

func TestALoweredOverlayPassesWithoutApproval(t *testing.T) {
	base := overlayed(2.0, newLinux)
	cur := overlayed(2.0, map[string]Budget{"a": {P95Ms: 4}, "b": {MedianMs: 20}})
	if vs := CheckBaseRunners(cur, base, nil); len(vs) != 0 {
		t.Errorf("got %v, want none", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(base, base, nil); len(vs) != 0 {
		t.Errorf("unchanged: got %v, want none", runnerViolations(vs))
	}
}

func TestTheApprovalIsInertOnceTheBaseHasTheOverlay(t *testing.T) {
	base := overlayed(2.0, newLinux)
	// The approval still sits in the file, but a looser overlay is a raise, not a new one.
	cur := overlayed(2.0, map[string]Budget{"a": {P95Ms: 5}, "b": {MedianMs: 40}})
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{linuxApproval}); len(vs) != 1 {
		t.Errorf("got %v, want the raise of b refused", runnerViolations(vs))
	}
}

// A new overlay scenario is judged on what the base's effective ceiling for it was.
func TestANewScenarioInAnExistingRunnerNeedsApproval(t *testing.T) {
	base := overlayed(2.0, map[string]Budget{"a": {P95Ms: 5}})
	cur := overlayed(2.0, newLinux)
	if vs := CheckBaseRunners(cur, base, nil); len(vs) != 1 || vs[0].Scenario != "runners.linux.b" {
		t.Errorf("got %v, want only b refused", runnerViolations(vs))
	}
}

func sameApproval(a, b RunnerApproval) bool {
	if a.Runner != b.Runner || a.Item != b.Item || a.OwnerWords != b.OwnerWords || a.Date != b.Date || len(a.Scenarios) != len(b.Scenarios) {
		return false
	}
	for k, v := range a.Scenarios {
		if b.Scenarios[k] != v {
			return false
		}
	}
	return true
}

func TestReadRunnerApprovals(t *testing.T) {
	dir := t.TempDir()
	if got, err := ReadRunnerApprovals(filepath.Join(dir, "none.json")); err != nil || len(got) != 0 {
		t.Errorf("missing file: %v, %v; want none and no error", got, err)
	}
	p := filepath.Join(dir, "a.json")
	body := `{"approvals": [], "runner_approvals": [{"runner": "linux", "item": "perf per runner ok", "owner_words": "2 ok and ok", "date": "2026-12-01", "scenarios": {"a": {"from_ms": 20, "budget_ms": 5}, "b": {"from_ms": 50, "budget_ms": 28}}}]}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRunnerApprovals(p)
	if err != nil || len(got) != 1 || !sameApproval(got[0], linuxApproval) {
		t.Errorf("got %+v, %v; want the entry", got, err)
	}
	if err := os.WriteFile(p, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRunnerApprovals(p); err == nil {
		t.Error("malformed file: no error")
	}
}

// The repository's own files: the base is the committed budgets without the runner overlay (what
// origin/main holds before this change), and the committed approvals must allow exactly this change.
func TestTheCommittedOverlayPassesTheBaseRuleWithTheCommittedApproval(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 1 || approvals[0].Runner != "linux" || approvals[0].Item != linuxApproval.Item ||
		approvals[0].OwnerWords != linuxApproval.OwnerWords || approvals[0].Date != linuxApproval.Date {
		t.Fatalf("runner approvals = %+v, want exactly the owner's linux one", approvals)
	}
	if vs := CheckBaseRunners(cur, base, approvals); len(vs) != 0 {
		t.Errorf("committed files: got %v, want none", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(cur, base, nil); len(vs) != 11 {
		t.Errorf("without the approval: got %d violations, want 11", len(vs))
	}
}

func committedChange(t *testing.T) (cur, base Budgets, approvals []RunnerApproval) {
	t.Helper()
	cur, err := ReadBudgets("../../perf-budgets.json")
	if err != nil {
		t.Fatal(err)
	}
	base = cur
	base.Runners = nil
	approvals, err = ReadRunnerApprovals("../../perf-approvals.json")
	if err != nil {
		t.Fatal(err)
	}
	return cur, base, approvals
}

func TestTheCommittedApprovalBindsEachBaseCeilingAndNewBudget(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 1 {
		t.Fatalf("runner approvals = %+v, want one", approvals)
	}
	for name, ov := range cur.Runners["linux"].Budgets {
		from := int(float64(base.Budgets[name].Ms()) * base.CIHeadroom)
		if got := approvals[0].Scenarios[name]; got.FromMs != from || got.BudgetMs != ov.Ms() {
			t.Errorf("%s: approval %+v, want from_ms %d and budget_ms %d", name, got, from, ov.Ms())
		}
	}
}

func TestRunChecksRunnerOverlaysAgainstTheBase(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cur := write("cur.json", `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}, "runners": {"linux": {"budgets": {"x": {"p95_ms": 5}}}}}`)
	base := write("base.json", `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}}`)
	with := write("with.json", `{"runner_approvals": [{"runner": "linux", "item": "perf per runner ok", "owner_words": "2 ok and ok", "date": "2026-12-01", "scenarios": {"x": {"from_ms": 20, "budget_ms": 5}}}]}`)
	measureX := func(Scenario, int) ([]time.Duration, error) { return []time.Duration{dur(1)}, nil }
	go1 := func(approvals string) (int, string) {
		var out, errb strings.Builder
		code := runWith([]string{"--budgets", cur, "--base-budgets", base, "--approvals", approvals}, &out, &errb, []Scenario{{Name: "x"}}, false, measureX)
		return code, out.String()
	}
	if code, out := go1(with); code != 0 {
		t.Errorf("approved overlay: exit %d, stdout %q; want 0", code, out)
	}
	if code, out := go1(filepath.Join(dir, "missing.json")); code != 1 || !strings.Contains(out, "runner overlay added") {
		t.Errorf("no approvals file: exit %d, stdout %q; want 1 naming the added overlay", code, out)
	}
}
