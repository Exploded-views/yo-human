package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// medBudgets is a median budget of 25 ms with the usual 2.0 headroom: 50 ms in CI.
const medBudgets = `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"median_ms": 25}}}`

// medianPlan records what measureAll asked of a stand-in measure: the scenario's Warmup and n.
type medianPlan struct {
	samples []time.Duration
	warmups []int
	ns      []int
}

func (m *medianPlan) measure(s Scenario, n int) ([]time.Duration, error) {
	m.warmups = append(m.warmups, s.Warmup)
	m.ns = append(m.ns, n)
	return m.samples, nil
}

func runMedian(t *testing.T, body string, m *medianPlan, ci bool) (code int, stdout string) {
	t.Helper()
	stubPause(t, nil)
	var out, errb strings.Builder
	code = runWith([]string{"--budgets", writeBudgets(t, body)}, &out, &errb, []Scenario{{Name: "x"}}, ci, m.measure)
	return code, out.String()
}

// mix is fast samples of 20 ms and slow ones of 200 ms, slow ones last.
func mix(fast, slow int) []time.Duration {
	var s []time.Duration
	for range fast {
		s = append(s, ms100(20))
	}
	for range slow {
		s = append(s, ms100(200))
	}
	return s
}

func TestMedianIsTheMiddleSample(t *testing.T) {
	in := []time.Duration{ms100(9), ms100(1), ms100(5), ms100(3), ms100(7)}
	if got := Median(in); got != ms100(5) {
		t.Errorf("median of 1,3,5,7,9ms = %v, want 5ms", got)
	}
	if in[0] != ms100(9) {
		t.Error("Median reordered its input")
	}
	if got := Median([]time.Duration{ms100(4)}); got != ms100(4) {
		t.Errorf("median of one sample = %v, want 4ms", got)
	}
	if got := Median(nil); got != 0 {
		t.Errorf("median of nothing = %v, want 0", got)
	}
}

// Of 31 samples the median shrugs off up to 15 slow ones; 14 (N/2 - 1) are well inside. At 200 ms
// each they fail a p95 budget, and not the median budget.
func TestMedianIgnoresUpToHalfMinusOneOutliers(t *testing.T) {
	m := &medianPlan{samples: mix(17, 14)}
	if P95(m.samples) <= ms100(50) {
		t.Fatal("the fixture must fail a p95 budget, or it proves nothing")
	}
	code, out := runMedian(t, medBudgets, m, true)
	if code != 0 || len(m.ns) != 1 {
		t.Errorf("exit %d after %d measurements, output %q; want exit 0 after 1 (14 outliers of 31 do not move the median)", code, len(m.ns), out)
	}
	m = &medianPlan{samples: mix(16, 15)}
	if code, out := runMedian(t, medBudgets, m, true); code != 0 {
		t.Errorf("exit %d, output %q; want exit 0 with 15 slow of 31, the most the median ignores", code, out)
	}
}

func TestMedianFailsWhenHalfTheRunsAreSlow(t *testing.T) {
	m := &medianPlan{samples: mix(15, 16)}
	code, out := runMedian(t, medBudgets, m, true)
	if code != 1 || len(m.ns) != 3 {
		t.Errorf("exit %d after %d measurements, output %q; want exit 1 after 3 (16 slow of 31 put the median at 200ms)", code, len(m.ns), out)
	}
	// Each re-measure gets the same plan as the first measurement: 31 runs after 3 warm-ups.
	if fmt.Sprint(m.ns) != "[31 31 31]" || fmt.Sprint(m.warmups) != "[3 3 3]" {
		t.Errorf("measured with n=%v warmups=%v, want n=[31 31 31] and warmups=[3 3 3]", m.ns, m.warmups)
	}
	if !strings.Contains(out, "x: median 200.0ms > budget 50.0ms (25ms x 2.0 CI headroom); first measurement median 200.0ms") {
		t.Errorf("output %q lacks the median violation naming both measurements", out)
	}
}

func TestMedianScenarioLineNamesTheMedian(t *testing.T) {
	m := &medianPlan{samples: mix(31, 0)}
	if _, out := runMedian(t, medBudgets, m, false); !strings.Contains(out, "x: median 20.0ms, budget 25ms (ci=false)\n") {
		t.Errorf("output %q lacks \"x: median 20.0ms, budget 25ms (ci=false)\"", out)
	}
}

// A median scenario is measured with 3 untimed warm-up runs and 31 timed ones; any other scenario
// keeps the budgets file's runs and the default single warm-up.
func TestOnlyAMedianScenarioGetsTheMedianPlan(t *testing.T) {
	m := &medianPlan{samples: mix(31, 0)}
	runMedian(t, medBudgets, m, false)
	if len(m.ns) != 1 || m.ns[0] != 31 || m.warmups[0] != 3 {
		t.Errorf("median scenario measured with n=%v warmups=%v, want n=31 and 3 warm-ups", m.ns, m.warmups)
	}
	m = &medianPlan{samples: mix(3, 0)}
	runMedian(t, heldBudgets, m, false)
	if len(m.ns) != 1 || m.ns[0] != 3 || m.warmups[0] != 0 {
		t.Errorf("p95 scenario measured with n=%v warmups=%v, want the file's 3 runs and the default warm-up", m.ns, m.warmups)
	}
}

func TestWarmUpRunsAreDiscarded(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	sc := Scenario{Name: "w", Argv: []string{"sh", "-c", "echo x >> " + log}, Warmup: 3}
	samples, err := measure(sc, 2)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	if got := strings.Count(string(b), "\n"); got != 5 || len(samples) != 2 {
		t.Errorf("%d runs logged, %d samples; want 5 runs (3 warm-up + 2 timed) and 2 samples", got, len(samples))
	}
}

// The first three runs are slow (a cold page cache, a first fsync); the timed ones are not.
func TestAFirstRunSpikeDoesNotCount(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	script := `echo x >> ` + log + `; if [ "$(wc -l < ` + log + `)" -le 3 ]; then sleep 0.3; fi`
	samples, err := measure(Scenario{Name: "w", Argv: []string{"sh", "-c", script}, Warmup: 3}, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range samples {
		if s > 200*time.Millisecond {
			t.Errorf("sample %v includes a warm-up spike: %v", s, samples)
		}
	}
}

func TestAMedianWarmUpThatExitsWrongIsStillAnError(t *testing.T) {
	_, err := measure(Scenario{Name: "w", Argv: []string{"sh", "-c", "exit 3"}, Warmup: 3}, 1)
	if err == nil || !strings.Contains(err.Error(), "warm-up") {
		t.Errorf("measure error %v; want a warm-up error", err)
	}
}

// What a real 2x slowdown does to hosted-selfcheck against the committed budget. A developer Mac's
// median is 19 ms (18.4 to 20.5 ms over five runs). The CI medians are from this PR's perf jobs at
// 86a6685 (docs/tdd/perf-median-red.txt): macos-latest 37.6 ms. The CI limit on macOS is 25 ms x 2.0
// = 50 ms, so a 2x slowdown fails there. On linux the CI limit is the runner overlay, not the
// default times the headroom; its 2x test is in runner_test.go.
const (
	macosMedian        = 37600 * time.Microsecond
	localTypicalMedian = 19 * time.Millisecond
)

func selfcheckBudgets(t *testing.T) Budgets {
	t.Helper()
	b, err := ReadBudgets("../../perf-budgets.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestARealDoubleSlowdownOfSelfcheckFails(t *testing.T) {
	b := selfcheckBudgets(t)
	for _, c := range []struct {
		name        string
		goos        string // the runner whose overlay (or lack of one) applies
		ci          bool
		typical     time.Duration
		doubleFails bool // false: the documented gap, a 2x slowdown passes
	}{
		{"macos-latest", "darwin", true, macosMedian, true},
		{"local", "darwin", false, localTypicalMedian, true},
	} {
		asRunner(t, c.goos)
		at := func(d time.Duration) []Violation {
			s := make([]time.Duration, 31)
			for i := range s {
				s[i] = d
			}
			return selfcheckOnly(Check(map[string][]time.Duration{"hosted-selfcheck": s}, b, c.ci))
		}
		if vs := at(c.typical); len(vs) != 0 {
			t.Errorf("%s: typical median %v fails: %v", c.name, c.typical, vs)
		}
		if vs := at(2 * c.typical); (len(vs) == 1) != c.doubleFails {
			t.Errorf("%s: a 2x slowdown (%v) gave %v, want it to fail: %t", c.name, 2*c.typical, vs, c.doubleFails)
		}
	}
}

// selfcheckOnly drops the "no scenario for this budget" violations of the other scenarios.
func selfcheckOnly(vs []Violation) []Violation {
	var out []Violation
	for _, v := range vs {
		if v.Scenario == "hosted-selfcheck" {
			out = append(out, v)
		}
	}
	return out
}

func TestOnlySelfcheckIsJudgedByItsMedian(t *testing.T) {
	for name, bud := range selfcheckBudgets(t).Budgets {
		if name == "hosted-selfcheck" {
			if bud.MedianMs < 1 || bud.P95Ms != 0 {
				t.Errorf("hosted-selfcheck budget = %+v, want a median budget only", bud)
			}
		} else if bud.P95Ms < 1 || bud.MedianMs != 0 {
			t.Errorf("%s budget = %+v, want a p95 budget only", name, bud)
		}
	}
}

func TestFailurePrintsTheRawSortedSamples(t *testing.T) {
	m := &medianPlan{samples: []time.Duration{ms100(200), ms100(20), ms100(30), ms100(20), ms100(90)}}
	code, out := runMedian(t, medBudgets, m, false)
	want := "x: samples (ms, sorted): 20.0 20.0 30.0 90.0 200.0\n"
	if code != 1 || strings.Count(out, want) != 1 {
		t.Errorf("exit %d, output %q; want exit 1 and exactly one line %q", code, out, want)
	}
	if m.samples[0] != ms100(200) {
		t.Error("printing the samples reordered them")
	}
}

func TestPassingMedianScenarioPrintsNoSamples(t *testing.T) {
	m := &medianPlan{samples: mix(31, 0)}
	if _, out := runMedian(t, medBudgets, m, false); strings.Contains(out, "samples (ms") {
		t.Errorf("output %q prints samples for a passing scenario", out)
	}
}

// A p95 scenario that fails prints no median samples line; each miss adds only the probe line. The
// verdict and exit code are unchanged (the probe line is new).
func TestP95ScenarioFailureKeepsItsVerdict(t *testing.T) {
	stubProbe(t, probeResult{d: ms100(5)}, probeResult{d: ms100(5)}, probeResult{d: ms100(5)})
	m := &medianPlan{samples: []time.Duration{ms100(31), ms100(31), ms100(31)}}
	code, out := runMedian(t, heldBudgets, m, false)
	probeLine := "x: slowest samples 31.0ms, 31.0ms, 31.0ms; disk probe (4 KiB write+fsync) 5.0ms\n"
	want := "x: p95 31.0ms, budget 30ms (ci=false)\n" + probeLine +
		"re-measuring 1 over-budget scenario(s) after a 5s pause\n" +
		"x: over budget, re-measure 1/2: p95 31.0ms (still over budget)\n" + probeLine +
		"re-measuring 1 over-budget scenario(s) after a 5s pause\n" +
		"x: over budget, re-measure 2/2: p95 31.0ms (still over budget)\n" + probeLine +
		"x: p95 31.0ms > budget 30.0ms; first measurement p95 31.0ms; re-measures p95 31.0ms, 31.0ms\n"
	if code != 1 || out != want {
		t.Errorf("exit %d, output %q; want exactly %q", code, out, want)
	}
}

func TestStepSummaryNamesTheMedian(t *testing.T) {
	file := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", file)
	m := &medianPlan{samples: mix(15, 16)}
	runMedian(t, medBudgets, m, true)
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "first median 200.0ms, re-measures median 200.0ms, 200.0ms, budget 25ms") {
		t.Errorf("summary %q, %v; want a line naming both medians", b, err)
	}
}

func TestReadBudgetsNeedsExactlyOneStatistic(t *testing.T) {
	for name, entry := range map[string]string{
		"both":     `{"p95_ms": 10, "median_ms": 10}`,
		"neither":  `{}`,
		"negative": `{"median_ms": -3}`,
	} {
		body := `{"runs": 5, "ci_headroom": 2.0, "budgets": {"bad": ` + entry + `}}`
		if _, err := ReadBudgets(writeBudgets(t, body)); err == nil || !strings.Contains(err.Error(), "bad") {
			t.Errorf("%s: err %v, want an error naming bad", name, err)
		}
	}
	b, err := ReadBudgets(writeBudgets(t, medBudgets))
	if err != nil || b.Budgets["x"].MedianMs != 25 {
		t.Errorf("a median budget: %+v, %v; want it read", b, err)
	}
}

func mixed(name string, bud Budget) Budgets {
	return Budgets{Runs: 20, CIHeadroom: 2.0, Budgets: map[string]Budget{name: bud}}
}

// A scenario cannot be loosened by changing its statistic: a median bound sits under a p95 bound of
// the same number, so p95 -> median is refused whatever the number; median -> p95 is a tightening
// when the number does not rise.
func TestCheckBaseStatisticSwitch(t *testing.T) {
	cases := []struct {
		name      string
		old, cur  Budget
		wantFalse string
	}{
		{"p95 to a lower median", Budget{P95Ms: 30}, Budget{MedianMs: 10}, "a: statistic switched p95 → median"},
		{"p95 to the same median", Budget{P95Ms: 30}, Budget{MedianMs: 30}, "a: statistic switched p95 → median"},
		{"median raised", Budget{MedianMs: 25}, Budget{MedianMs: 30}, "a: budget raised 25ms → 30ms"},
		{"median to a higher p95", Budget{MedianMs: 25}, Budget{P95Ms: 40}, "a: budget raised 25ms → 40ms"},
		{"median removed", Budget{MedianMs: 25}, Budget{}, "a: budget removed"},
	}
	for _, c := range cases {
		cur := mixed("a", c.cur)
		if c.name == "median removed" {
			cur = Budgets{Runs: 20, CIHeadroom: 2.0, Budgets: map[string]Budget{}}
		}
		vs := CheckBase(cur, mixed("a", c.old))
		if len(vs) != 1 || vs[0].String() != c.wantFalse {
			t.Errorf("%s: got %v, want exactly [%s]", c.name, vs, c.wantFalse)
		}
	}
	for name, p := range map[string][2]Budget{
		"median unchanged":    {{MedianMs: 25}, {MedianMs: 25}},
		"median lowered":      {{MedianMs: 25}, {MedianMs: 20}},
		"median to p95 equal": {{MedianMs: 25}, {P95Ms: 25}},
		"median to lower p95": {{MedianMs: 25}, {P95Ms: 20}},
	} {
		if vs := CheckBase(mixed("a", p[1]), mixed("a", p[0])); len(vs) != 0 {
			t.Errorf("%s: got %v, want none", name, vs)
		}
	}
}

func TestRunRefusesAQuietSwitchToMedianAgainstTheBase(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.json")
	if err := os.WriteFile(basePath, []byte(`{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 30}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stubPause(t, nil)
	var out, errb strings.Builder
	m := &medianPlan{samples: mix(31, 0)}
	code := runWith([]string{"--budgets", writeBudgets(t, medBudgets), "--base-budgets", basePath}, &out, &errb, []Scenario{{Name: "x"}}, false, m.measure)
	if code != 1 || !strings.Contains(out.String(), "x: statistic switched p95 → median") {
		t.Errorf("exit %d, stdout %q; want 1 naming the switch", code, out.String())
	}
}
