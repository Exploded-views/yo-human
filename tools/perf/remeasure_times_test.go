package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A scenario that misses is re-measured up to remeasureTimes (2) times, with one pause before each,
// and fails only if all 3 measurements (the first and both re-measures) are over budget (#106).

func TestRemeasureTimesIsTwo(t *testing.T) {
	if remeasureTimes != 2 {
		t.Errorf("remeasureTimes = %d, want 2", remeasureTimes)
	}
}

func TestAStallThatClearsOnTheLastRemeasurePasses(t *testing.T) {
	sc := &scripted{p95: map[string][]int{"x": {215, 90, 7}}}
	code, out := runScripted(t, sc, true)
	if code != 0 || sc.calls["x"] != 3 {
		t.Fatalf("exit %d after %d measurements, output %q; want exit 0 after 3 (the first and 2 re-measures)", code, sc.calls["x"], out)
	}
	for _, want := range []string{
		"x: over budget, re-measure 1/2: p95 90.0ms (still over budget)",
		"x: over budget, re-measure 2/2: p95 7.0ms (passes; the first miss was probably a runner stall)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q lacks %q", out, want)
		}
	}
}

// Still over after 2 re-measures fails, and gets no third re-measure.
func TestOverOnBothRemeasuresFailsNamingAllThreeValuesAndStops(t *testing.T) {
	sc := &scripted{p95: map[string][]int{"x": {215, 90, 80, 70}}}
	code, out := runScripted(t, sc, true)
	if code != 1 || sc.calls["x"] != 3 {
		t.Fatalf("exit %d after %d measurements, output %q; want exit 1 after 3", code, sc.calls["x"], out)
	}
	for _, want := range []string{
		"x: p95 80.0ms > budget 60.0ms",
		"first measurement p95 215.0ms",
		"re-measures p95 90.0ms, 80.0ms",
		"x: over budget, re-measure 2/2: p95 80.0ms (still over budget)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q lacks %q", out, want)
		}
	}
	if strings.Contains(out, "re-measure 3/") || strings.Contains(out, "70.0ms") {
		t.Errorf("output %q has a third re-measure", out)
	}
}

func TestWarnOnlyRunnerWarnsAfterBothRemeasures(t *testing.T) {
	code, out, summary := runAt(t, "darwin", warnBody, true, 25)
	if code != 0 || !strings.Contains(out, warnLine) {
		t.Fatalf("exit %d, stdout %q; want 0 with a warning", code, out)
	}
	calls := strings.Count(out, "over budget, re-measure ")
	if calls != 2 {
		t.Errorf("%d re-measure lines in %q; want 2", calls, out)
	}
	if !strings.Contains(summary, "warned: over budget on all 2 re-measures too") || strings.Contains(summary, "FAILED") {
		t.Errorf("summary %q; want warned after both, not FAILED", summary)
	}
}

func TestWithinBudgetFirstIsNeverRemeasured(t *testing.T) {
	sc := &scripted{p95: map[string][]int{"x": {60}}}
	got := stubPause(t, sc)
	var out, errb strings.Builder
	code := runWith([]string{"--budgets", writeBudgets(t, heldBudgets)}, &out, &errb, []Scenario{{Name: "x"}}, true, sc.measure)
	if code != 0 || sc.calls["x"] != 1 || len(*got) != 0 || strings.Contains(out.String(), "re-measure") {
		t.Errorf("exit %d, %d measurements, pauses %v, output %q; want exit 0, 1 measurement, no pause", code, sc.calls["x"], *got, out.String())
	}
}

func TestPauseIsCalledOncePerRemeasure(t *testing.T) {
	for name, c := range map[string]struct {
		p95        []int
		remeasures int
	}{
		"clears on 1": {[]int{215, 7}, 1},
		"clears on 2": {[]int{215, 90, 7}, 2},
		"never":       {[]int{215, 90, 80}, 2},
	} {
		sc := &scripted{p95: map[string][]int{"x": c.p95}}
		got := stubPause(t, sc)
		var out, errb strings.Builder
		runWith([]string{"--budgets", writeBudgets(t, heldBudgets)}, &out, &errb, []Scenario{{Name: "x"}}, true, sc.measure)
		if len(*got) != c.remeasures || sc.calls["x"] != c.remeasures+1 {
			t.Errorf("%s: %d pauses, %d measurements; want %d pauses and %d measurements", name, len(*got), sc.calls["x"], c.remeasures, c.remeasures+1)
		}
		for _, d := range *got {
			if d != remeasurePause {
				t.Errorf("%s: pause of %v, want %v", name, d, remeasurePause)
			}
		}
		// Each pause comes right before a re-measure.
		want := "x" + strings.Repeat(",pause,x", c.remeasures)
		if got := strings.Join(sc.log, ","); got != want {
			t.Errorf("%s: call log %q; want %q (a pause right before each re-measure, none after)", name, got, want)
		}
	}
}

func TestStepSummaryListsEveryValueOnOneLine(t *testing.T) {
	file := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", file)
	runScripted(t, &scripted{p95: map[string][]int{"x": {215, 90, 80}}}, true)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 {
		t.Fatalf("summary %q; want one line", b)
	}
	for _, want := range []string{"first p95 215.0ms", "re-measures p95 90.0ms, 80.0ms", "budget 30ms", "FAILED: over budget on all 2 re-measures too"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("summary line %q lacks %q", lines[0], want)
		}
	}
	// A pass on re-measure 2 says which one.
	t.Setenv("GITHUB_STEP_SUMMARY", filepath.Join(t.TempDir(), "s2.md"))
	file2 := os.Getenv("GITHUB_STEP_SUMMARY")
	runScripted(t, &scripted{p95: map[string][]int{"x": {215, 90, 7}}}, true)
	b2, err := os.ReadFile(file2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b2), "passed on re-measure 2 of 2") || !strings.Contains(string(b2), "90.0ms, 7.0ms") {
		t.Errorf("summary %q; want it to say it passed on re-measure 2 of 2 and list 90.0ms, 7.0ms", b2)
	}
}

// One scenario fails all 3 measurements and another passes on re-measure 1: the failure names only the first.
func TestOneFailsAllThreeWhileAnotherPassesOnRemeasureOne(t *testing.T) {
	sc := &scripted{p95: map[string][]int{"a": {215, 90, 80}, "b": {215, 7}}}
	stubPause(t, sc)
	code, out := runTwo(t, sc)
	if code != 1 || sc.calls["a"] != 3 || sc.calls["b"] != 2 {
		t.Fatalf("exit %d, a measured %d, b measured %d, output %q; want exit 1, 3 and 2", code, sc.calls["a"], sc.calls["b"], out)
	}
	if !strings.Contains(out, "a: p95 80.0ms > budget 60.0ms") || strings.Contains(out, "b: p95 7.0ms >") {
		t.Errorf("output %q; want a failure naming a and none naming b", out)
	}
	if n := strings.Count(out, "> budget"); n != 1 {
		t.Errorf("%d failure lines in %q; want 1", n, out)
	}
}

// Two scenarios re-measure in rounds: one pause per round, and a scenario that passed drops out.
func TestRemeasureRoundsDropScenariosThatPass(t *testing.T) {
	sc := &scripted{p95: map[string][]int{"a": {215, 7}, "b": {215, 90, 7}}}
	got := stubPause(t, sc)
	code, out := runTwo(t, sc)
	if code != 0 {
		t.Fatalf("exit %d, output %q; want 0", code, out)
	}
	if want := "a,b,pause,a,b,pause,b"; strings.Join(sc.log, ",") != want || len(*got) != 2 {
		t.Errorf("call log %v, pauses %v; want %s with 2 pauses", sc.log, *got, want)
	}
}
