package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// An over-budget measurement is followed by a line naming its 3 slowest samples and a disk probe, so a
// runner can tell a disk stall from a slow code path. The gate, budgets and exit codes do not change.

// sampled stands in for measure: each call for a scenario returns its next scripted set of samples (ms).
type sampled struct {
	sets  map[string][][]int
	calls map[string]int
}

func (s *sampled) measure(sc Scenario, _ int) ([]time.Duration, error) {
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	i := s.calls[sc.Name]
	s.calls[sc.Name]++
	var out []time.Duration
	for _, v := range s.sets[sc.Name][i] {
		out = append(out, ms100(v))
	}
	return out, nil
}

// probeResult is one scripted answer of the fake disk probe.
type probeResult struct {
	d   time.Duration
	err error
}

// fakeProbe replaces probe, answering with the scripted results in order and counting calls.
type fakeProbe struct {
	results []probeResult
	calls   int
	dirs    []string
}

func stubProbe(t *testing.T, results ...probeResult) *fakeProbe {
	t.Helper()
	fp := &fakeProbe{results: results}
	old := probe
	probe = func(dir string) (time.Duration, error) {
		fp.dirs = append(fp.dirs, dir)
		i := fp.calls
		fp.calls++
		if i >= len(fp.results) {
			return 0, errors.New("unscripted probe call")
		}
		return fp.results[i].d, fp.results[i].err
	}
	t.Cleanup(func() { probe = old })
	return fp
}

// runSampled runs scenario x (30ms budget, 60ms in CI) over the scripted samples, with the step
// summary going to a file. It returns the exit code, stdout, the summary and the measurement count.
func runSampled(t *testing.T, sets [][]int) (code int, stdout, summary string, measured int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", file)
	stubPause(t, nil)
	sm := &sampled{sets: map[string][][]int{"x": sets}}
	var out, errb strings.Builder
	code = runWith([]string{"--budgets", writeBudgets(t, heldBudgets)}, &out, &errb, []Scenario{{Name: "x"}}, true, sm.measure)
	b, _ := os.ReadFile(file)
	return code, out.String(), string(b), sm.calls["x"]
}

// lineAfter returns the stdout line right after the first line that starts with prefix.
func lineAfter(t *testing.T, out, prefix string) string {
	t.Helper()
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, prefix) {
			if i+1 >= len(lines) {
				t.Fatalf("no line after %q in %q", prefix, out)
			}
			return lines[i+1]
		}
	}
	t.Fatalf("no line starting %q in %q", prefix, out)
	return ""
}

// wantLinesAfter checks, for each prefix, the stdout line right after it.
func wantLinesAfter(t *testing.T, out string, want map[string]string) {
	t.Helper()
	for prefix, w := range want {
		if got := lineAfter(t, out, prefix); got != w {
			t.Errorf("line after %q is %q; want %q", prefix, got, w)
		}
	}
}

// wantNoEmptyDir fails if the probe was ever called with an empty dir.
func wantNoEmptyDir(t *testing.T, dirs []string) {
	t.Helper()
	for _, d := range dirs {
		if d == "" {
			t.Error("probe called with an empty dir")
		}
	}
}

// wantSameVerdicts fails unless every violation line in want also appears in got.
func wantSameVerdicts(t *testing.T, want, got string) {
	t.Helper()
	for _, l := range strings.Split(want, "\n") {
		if strings.Contains(l, "> budget") && !strings.Contains(got, l) {
			t.Errorf("output %q lacks the violation %q seen with working probes", got, l)
		}
	}
}

func TestOverOnAllThreeProbesAfterEachMeasurement(t *testing.T) {
	fp := stubProbe(t, probeResult{d: ms100(12)}, probeResult{d: ms100(340)}, probeResult{d: ms100(5)})
	code, out, summary, measured := runSampled(t, [][]int{
		{10, 215, 30, 90},
		{70, 65, 100, 80},
		{61, 99, 62, 63},
	})
	if code != 1 || measured != 3 {
		t.Fatalf("exit %d after %d measurements, output %q; want exit 1 after 3", code, measured, out)
	}
	if fp.calls != 3 {
		t.Errorf("%d probe calls; want 3 (one per over-budget measurement)", fp.calls)
	}
	wantNoEmptyDir(t, fp.dirs)
	wantLinesAfter(t, out, map[string]string{
		"x: p95 215.0ms, budget":                      "x: slowest samples 215.0ms, 90.0ms, 30.0ms; disk probe (4 KiB write+fsync) 12.0ms",
		"x: over budget, re-measure 1/2: p95 100.0ms": "x: slowest samples 100.0ms, 80.0ms, 70.0ms; disk probe (4 KiB write+fsync) 340.0ms",
		"x: over budget, re-measure 2/2: p95 99.0ms":  "x: slowest samples 99.0ms, 63.0ms, 62.0ms; disk probe (4 KiB write+fsync) 5.0ms",
	})
	if n := strings.Count(out, "disk probe (4 KiB write+fsync)"); n != 3 {
		t.Errorf("%d probe lines in %q; want 3", n, out)
	}
	if !strings.Contains(summary, "FAILED") || !strings.Contains(summary, "; disk probes 12.0ms, 340.0ms, 5.0ms") {
		t.Errorf("summary %q; want FAILED with \"; disk probes 12.0ms, 340.0ms, 5.0ms\"", summary)
	}
	if n := strings.Count(strings.TrimSpace(summary), "\n"); n != 0 {
		t.Errorf("summary %q; want one line", summary)
	}
}

func TestWithinBudgetFirstMeasurementPrintsNoProbeLineAndCallsNoProbe(t *testing.T) {
	fp := stubProbe(t)
	code, out, summary, measured := runSampled(t, [][]int{{10, 20, 30}})
	if code != 0 || measured != 1 {
		t.Fatalf("exit %d after %d measurements, output %q; want exit 0 after 1", code, measured, out)
	}
	if fp.calls != 0 {
		t.Errorf("%d probe calls; want 0", fp.calls)
	}
	if strings.Contains(out, "disk probe") || strings.Contains(out, "slowest samples") {
		t.Errorf("output %q has a probe line for a measurement within budget", out)
	}
	if summary != "" {
		t.Errorf("summary %q; want none for a scenario that never missed", summary)
	}
}

func TestPassOnRemeasureOneProbesOnlyTheMiss(t *testing.T) {
	fp := stubProbe(t, probeResult{d: ms100(12)})
	code, out, summary, measured := runSampled(t, [][]int{
		{10, 215, 30},
		{7, 8, 9},
	})
	if code != 0 || measured != 2 {
		t.Fatalf("exit %d after %d measurements, output %q; want exit 0 after 2", code, measured, out)
	}
	if fp.calls != 1 {
		t.Errorf("%d probe calls; want 1", fp.calls)
	}
	if n := strings.Count(out, "disk probe (4 KiB write+fsync)"); n != 1 {
		t.Errorf("%d probe lines in %q; want 1", n, out)
	}
	if got, want := lineAfter(t, out, "x: p95 215.0ms, budget"), "x: slowest samples 215.0ms, 30.0ms, 10.0ms; disk probe (4 KiB write+fsync) 12.0ms"; got != want {
		t.Errorf("line after the first measurement is %q; want %q", got, want)
	}
	if !strings.Contains(summary, "passed on re-measure 1 of 2") || !strings.Contains(summary, "; disk probes 12.0ms") {
		t.Errorf("summary %q; want a pass on re-measure 1 naming 1 probe, 12.0ms", summary)
	}
	if strings.Contains(summary, "12.0ms, ") {
		t.Errorf("summary %q names more than 1 probe", summary)
	}
}

func TestPassOnRemeasureTwoNamesBothProbes(t *testing.T) {
	stubProbe(t, probeResult{d: ms100(12)}, probeResult{d: ms100(340)})
	code, out, summary, _ := runSampled(t, [][]int{
		{10, 215, 30},
		{70, 90, 80},
		{7, 8, 9},
	})
	if code != 0 {
		t.Fatalf("exit %d, output %q; want 0", code, out)
	}
	if !strings.Contains(summary, "passed on re-measure 2 of 2") || !strings.Contains(summary, "; disk probes 12.0ms, 340.0ms") {
		t.Errorf("summary %q; want a pass on re-measure 2 naming probes 12.0ms, 340.0ms", summary)
	}
}

func TestAProbeErrorIsReportedAndChangesNothingElse(t *testing.T) {
	sets := [][]int{
		{10, 215, 30, 90},
		{70, 65, 100, 80},
		{61, 99, 62, 63},
	}
	stubProbe(t, probeResult{d: ms100(12)}, probeResult{d: ms100(12)}, probeResult{d: ms100(12)})
	wantCode, wantOut, _, _ := runSampled(t, sets)

	stubProbe(t, probeResult{d: ms100(12)}, probeResult{err: errors.New("boom")}, probeResult{d: ms100(5)})
	code, out, summary, measured := runSampled(t, sets)
	if code != wantCode || code != 1 || measured != 3 {
		t.Fatalf("exit %d after %d measurements; want exit %d after 3, the same as with working probes", code, measured, wantCode)
	}
	if got, want := lineAfter(t, out, "x: over budget, re-measure 1/2:"), "x: slowest samples 100.0ms, 80.0ms, 70.0ms; disk probe failed: boom"; got != want {
		t.Errorf("line after re-measure 1 is %q; want %q", got, want)
	}
	if strings.Count(out, "disk probe failed") != 1 {
		t.Errorf("output %q; want exactly one failed probe line", out)
	}
	wantSameVerdicts(t, wantOut, out)
	if !strings.Contains(summary, "FAILED") || !strings.Contains(summary, "; disk probes 12.0ms, failed, 5.0ms") {
		t.Errorf("summary %q; want FAILED with \"; disk probes 12.0ms, failed, 5.0ms\"", summary)
	}
}

func TestAProbeErrorOnAWarnOnlyRunnerStillWarns(t *testing.T) {
	stubProbe(t,
		probeResult{err: errors.New("boom")}, probeResult{err: errors.New("boom")}, probeResult{err: errors.New("boom")})
	code, out, summary := runAt(t, "darwin", warnBody, true, 25)
	if code != 0 || !strings.Contains(out, warnLine) {
		t.Fatalf("exit %d, stdout %q; want 0 with a warning", code, out)
	}
	if !strings.Contains(out, "disk probe failed: boom") {
		t.Errorf("stdout %q lacks the failed probe line", out)
	}
	if !strings.Contains(summary, "warned") || !strings.Contains(summary, "; disk probes failed, failed, failed") {
		t.Errorf("summary %q; want warned with \"; disk probes failed, failed, failed\"", summary)
	}
}

func TestFewerThanThreeSamplesListsWhatThereIs(t *testing.T) {
	for name, c := range map[string]struct {
		first []int
		want  string
	}{
		"two": {[]int{70, 215}, "x: slowest samples 215.0ms, 70.0ms; disk probe (4 KiB write+fsync) 12.0ms"},
		"one": {[]int{215}, "x: slowest samples 215.0ms; disk probe (4 KiB write+fsync) 12.0ms"},
	} {
		stubProbe(t, probeResult{d: ms100(12)})
		code, out, _, _ := runSampled(t, [][]int{c.first, {7}})
		if code != 0 {
			t.Fatalf("%s: exit %d, output %q; want 0", name, code, out)
		}
		if got := lineAfter(t, out, "x: p95 215.0ms, budget"); got != c.want {
			t.Errorf("%s: line %q; want %q", name, got, c.want)
		}
	}
}

func TestDiskProbeTimesAWriteAndLeavesTheDirEmpty(t *testing.T) {
	dir := t.TempDir()
	d, err := diskProbe(dir)
	if err != nil || d <= 0 {
		t.Fatalf("diskProbe = %v, %v; want a duration > 0 and no error", d, err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("diskProbe left %d entries in the dir", len(ents))
	}
}

func TestSlowestLeavesTheCallerSliceInOrder(t *testing.T) {
	in := []time.Duration{ms100(3), ms100(9), ms100(1), ms100(7)}
	orig := append([]time.Duration(nil), in...)
	got := slowest(in)
	if !reflect.DeepEqual(in, orig) {
		t.Errorf("slowest reordered its input: %v; want %v", in, orig)
	}
	if want := []time.Duration{ms100(9), ms100(7), ms100(3)}; !reflect.DeepEqual(got, want) {
		t.Errorf("slowest = %v; want %v", got, want)
	}
}

func TestARealProbeErrorNamesTheProbeOnce(t *testing.T) {
	old := probe
	probe = diskProbe
	t.Cleanup(func() { probe = old })
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	line, res := probeLine("x", []time.Duration{ms100(5)})
	if res != "failed" {
		t.Errorf("result %q; want \"failed\"", res)
	}
	if !strings.HasPrefix(line, "x: slowest samples 5.0ms; disk probe failed: ") {
		t.Errorf("line %q; want the prefix \"x: slowest samples 5.0ms; disk probe failed: \"", line)
	}
	if n := strings.Count(line, "disk probe"); n != 1 {
		t.Errorf("line %q names the probe %d times; want once", line, n)
	}
}

func TestASubTenthMillisecondProbePrintsMicroseconds(t *testing.T) {
	for name, c := range map[string]struct {
		d       time.Duration
		printed string
	}{
		"42us":  {42 * time.Microsecond, "42µs"},
		"100us": {100 * time.Microsecond, "0.1ms"},
	} {
		stubProbe(t, probeResult{d: c.d})
		code, out, summary, _ := runSampled(t, [][]int{{10, 215, 30}, {7, 8, 9}})
		if code != 0 {
			t.Fatalf("%s: exit %d, output %q; want 0", name, code, out)
		}
		want := "x: slowest samples 215.0ms, 30.0ms, 10.0ms; disk probe (4 KiB write+fsync) " + c.printed
		if got := lineAfter(t, out, "x: p95 215.0ms, budget"); got != want {
			t.Errorf("%s: line %q; want %q", name, got, want)
		}
		if !strings.Contains(summary, "; disk probes "+c.printed) {
			t.Errorf("%s: summary %q; want \"; disk probes %s\"", name, summary, c.printed)
		}
	}
}

func TestTheProbeIsStubbedByDefault(t *testing.T) {
	d, err := probe(filepath.Join(t.TempDir(), "missing"))
	if err != nil || d <= 0 {
		t.Errorf("probe = %v, %v; want a duration > 0 and no error (the real probe must not run in tests)", d, err)
	}
}

func TestDiskProbeOnAMissingDirIsAnError(t *testing.T) {
	if _, err := diskProbe(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Error("diskProbe on a missing dir returned no error")
	}
}
