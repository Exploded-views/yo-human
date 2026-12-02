package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const warnBody = `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}, "runners": {"darwin": {"warn_only": true}, "linux": {"budgets": {"x": {"p95_ms": 5}}}}}`

// runAt runs the tool as goos, with every measurement of x at ms, and returns the exit code, stdout
// and the step summary.
func runAt(t *testing.T, goos, body string, ci bool, ms float64, extra ...string) (int, string, string) {
	t.Helper()
	asRunner(t, goos)
	stubPause(t, nil)
	summary := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	measureX := func(Scenario, int) ([]time.Duration, error) { return []time.Duration{dur(ms)}, nil }
	var out, errb strings.Builder
	args := append([]string{"--budgets", writeBudgets(t, body)}, extra...)
	code := runWith(args, &out, &errb, []Scenario{{Name: "x"}}, ci, measureX)
	raw, _ := os.ReadFile(summary)
	return code, out.String(), string(raw)
}

const warnLine = "::warning::perf x: p95 25.0ms over budget 20.0ms (warn-only on this runner)"

func TestWarnOnlyRunnerReportsAMissAsAWarningAndExitsZero(t *testing.T) {
	code, out, summary := runAt(t, "darwin", warnBody, true, 25)
	if code != 0 || !strings.Contains(out, warnLine) {
		t.Errorf("exit %d, stdout %q; want 0 with %q", code, out, warnLine)
	}
	if !strings.Contains(summary, "perf x: p95 25.0ms over budget 20.0ms (warn-only on this runner)") {
		t.Errorf("step summary %q lacks the warning text", summary)
	}
	if strings.Contains(summary, "FAILED") || !strings.Contains(summary, "warned: over budget on all 2 re-measures too") {
		t.Errorf("step summary %q; want the re-measure line to say it warned, not FAILED", summary)
	}
	if strings.Contains(out, "x: p95 25.0ms > budget") {
		t.Errorf("stdout %q still prints the failure", out)
	}
}

func TestWarnOnlyRunnerWithinBudgetPrintsNoWarning(t *testing.T) {
	code, out, _ := runAt(t, "darwin", warnBody, true, 15)
	if code != 0 || strings.Contains(out, "::warning::") {
		t.Errorf("exit %d, stdout %q; want 0 and no warning", code, out)
	}
}

func TestADarwinRunWithoutWarnOnlyStillFails(t *testing.T) {
	body := `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}}`
	if code, out, _ := runAt(t, "darwin", body, true, 25); code != 1 || strings.Contains(out, "::warning::") {
		t.Errorf("exit %d, stdout %q; want 1 and no warning", code, out)
	}
}

func TestLinuxStillFailsWithADarwinWarnOnlyEntry(t *testing.T) {
	code, out, _ := runAt(t, "linux", warnBody, true, 8)
	if code != 1 || strings.Contains(out, "::warning::") {
		t.Errorf("exit %d, stdout %q; want 1 against the 5ms overlay and no warning", code, out)
	}
}

func TestWarnOnlyIsIgnoredOutsideCI(t *testing.T) {
	if code, out, _ := runAt(t, "darwin", warnBody, false, 15); code != 1 || strings.Contains(out, "::warning::") {
		t.Errorf("not CI: exit %d, stdout %q; want 1 against the plain 10ms and no warning", code, out)
	}
}

func TestWarnOnlyDoesNotSoftenTheBinarySizeBudget(t *testing.T) {
	body := `{"runs": 3, "ci_headroom": 2.0, "binary_bytes": 1, "budgets": {"x": {"p95_ms": 10}}, "runners": {"darwin": {"warn_only": true}}}`
	bin := writeBudgets(t, body) // any file longer than one byte
	code, out, _ := runAt(t, "darwin", body, true, 1, "--binary", bin)
	if code != 1 || !strings.Contains(out, "binary: ") {
		t.Errorf("exit %d, stdout %q; want 1 naming the binary", code, out)
	}
}

func TestWarnOnlyDoesNotSoftenAMissingScenario(t *testing.T) {
	body := `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}, "y": {"p95_ms": 10}}, "runners": {"darwin": {"warn_only": true}}}`
	code, out, _ := runAt(t, "darwin", body, true, 1)
	if code != 1 || !strings.Contains(out, "y: no scenario for this budget") {
		t.Errorf("exit %d, stdout %q; want 1 naming the missing scenario", code, out)
	}
}

func TestAWarnOnlyEntryNeedsNoBudgets(t *testing.T) {
	b, err := ReadBudgets(writeBudgets(t, warnBody))
	if err != nil || !b.Runners["darwin"].WarnOnly || len(b.Runners["darwin"].Budgets) != 0 {
		t.Errorf("got %+v, %v; want a darwin entry with only warn_only", b.Runners["darwin"], err)
	}
}

func TestAnUnwritableSummaryIsReportedAndTheWarningStillPrints(t *testing.T) {
	asRunner(t, "darwin")
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(t.TempDir(), "no", "such", "dir", "s.md"))
	b, err := ReadBudgets(writeBudgets(t, warnBody))
	if err != nil {
		t.Fatal(err)
	}
	var out, errb strings.Builder
	reportWarnings(&out, &errb, []Violation{{"x", "p95 25.0ms > budget 20.0ms"}}, map[string][]time.Duration{"x": {dur(25)}}, b, true)
	if !strings.Contains(out.String(), warnLine) || !strings.Contains(errb.String(), "step summary") {
		t.Errorf("stdout %q, stderr %q; want the warning and a step-summary error", out.String(), errb.String())
	}
	if err := appendSummaryLine("", "x"); err != nil {
		t.Errorf("no path: %v, want nil", err)
	}
}

func TestBaseCheckErrorsAreReported(t *testing.T) {
	good := writeBudgets(t, warnBody)
	b, err := ReadBudgets(good)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checkAgainstBase(b, filepath.Join(t.TempDir(), "none.json"), good); err == nil {
		t.Error("missing base file: no error")
	}
	if _, err := checkAgainstBase(b, good, t.TempDir()); err == nil {
		t.Error("approvals path is a directory: no error")
	}
	if OverBudget("nope", []time.Duration{dur(99)}, b, true) {
		t.Error("a scenario with no budget is over budget")
	}
}

// The base rule for warn_only.

func withWarn(b Budgets, warn bool) Budgets {
	b.Runners = map[string]Runner{"darwin": {WarnOnly: warn}}
	return b
}

var warnApproval = RunnerApproval{Runner: "darwin", WarnOnly: true, OwnerWords: "perf a", Date: "2026-12-01"}

func TestANewWarnOnlyNeedsTheOwnersApproval(t *testing.T) {
	cur, base := withWarn(overlayed(2.0, nil), true), overlayed(2.0, nil)
	vs := CheckBaseRunners(cur, base, nil)
	if len(vs) != 1 || vs[0].Scenario != "runners.darwin.warn_only" || !strings.Contains(vs[0].Message, "warn_only added") {
		t.Errorf("no approval: got %v, want warn_only refused", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{warnApproval}); len(vs) != 0 {
		t.Errorf("the exact approval: got %v, want none", runnerViolations(vs))
	}
	// An existing runner entry going from absent or false to true is the same loosening.
	if vs := CheckBaseRunners(cur, withWarn(overlayed(2.0, nil), false), nil); len(vs) != 1 {
		t.Errorf("false to true: got %v, want it refused", runnerViolations(vs))
	}
}

func TestOnlyTheExactApprovalAllowsWarnOnly(t *testing.T) {
	with := func(f func(*RunnerApproval)) RunnerApproval { a := warnApproval; f(&a); return a }
	for name, a := range map[string]RunnerApproval{
		"another runner":     with(func(a *RunnerApproval) { a.Runner = "linux" }),
		"other words":        with(func(a *RunnerApproval) { a.OwnerWords = "perf b" }),
		"no words":           with(func(a *RunnerApproval) { a.OwnerWords = "" }),
		"another date":       with(func(a *RunnerApproval) { a.Date = "2026-12-02" }),
		"no date":            with(func(a *RunnerApproval) { a.Date = "" }),
		"not a warn_only":    with(func(a *RunnerApproval) { a.WarnOnly = false }),
		"the linux approval": linuxApproval,
		"with a scenario":    with(func(a *RunnerApproval) { a.Scenarios = map[string]RunnerApproved{"a": {FromMs: 20, BudgetMs: 5}} }),
	} {
		vs := CheckBaseRunners(withWarn(overlayed(2.0, nil), true), overlayed(2.0, nil), []RunnerApproval{a})
		if len(vs) != 1 {
			t.Errorf("%s: got %v, want warn_only refused", name, runnerViolations(vs))
		}
	}
}

// "perf a" is the owner's decision about macOS only: no other GOOS can ever be made warn-only by it.
func TestWarnOnlyOnAnotherRunnerCanNeverBeApproved(t *testing.T) {
	for _, goos := range []string{"linux", "freebsd", "windows"} {
		cur := overlayed(2.0, nil)
		cur.Runners = map[string]Runner{goos: {WarnOnly: true}}
		a := warnApproval
		a.Runner = goos
		vs := CheckBaseRunners(cur, overlayed(2.0, nil), []RunnerApproval{a})
		if len(vs) != 1 || vs[0].Scenario != "runners."+goos+".warn_only" {
			t.Errorf("%s: got %v, want exactly its warn_only refused", goos, runnerViolations(vs))
		}
		// The unmodified darwin approval does not cover another runner either.
		vs = CheckBaseRunners(cur, overlayed(2.0, nil), []RunnerApproval{warnApproval})
		if len(vs) != 1 || vs[0].Scenario != "runners."+goos+".warn_only" {
			t.Errorf("%s with the darwin approval: got %v, want exactly its warn_only refused", goos, runnerViolations(vs))
		}
	}
}

func TestWarnOnlyTrueToFalseNeedsNoApproval(t *testing.T) {
	cur, base := withWarn(overlayed(2.0, nil), false), withWarn(overlayed(2.0, nil), true)
	if vs := CheckBaseRunners(cur, base, nil); len(vs) != 0 {
		t.Errorf("true to false: got %v, want none", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(overlayed(2.0, nil), base, nil); len(vs) != 0 {
		t.Errorf("entry removed: got %v, want none", runnerViolations(vs))
	}
}

func TestTheWarnOnlyApprovalIsInertOnceTheBaseHasIt(t *testing.T) {
	both := withWarn(overlayed(2.0, nil), true)
	if vs := CheckBaseRunners(both, both, nil); len(vs) != 0 {
		t.Errorf("base and cur warn_only, no approval: got %v, want none", runnerViolations(vs))
	}
	// Dropping it and putting it back is two changes: the second one needs the approval again.
	if vs := CheckBaseRunners(both, withWarn(overlayed(2.0, nil), false), nil); len(vs) != 1 {
		t.Errorf("back to true: got %v, want it refused", runnerViolations(vs))
	}
}
