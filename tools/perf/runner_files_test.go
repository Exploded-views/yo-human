package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The repository's own files: the base is the committed budgets without the runner overlay (what
// origin/main holds before this change), and the committed approvals must allow exactly this change.
func TestTheCommittedOverlayPassesTheBaseRuleWithTheCommittedApproval(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 2 || approvals[0].Runner != "linux" || approvals[0].Item != linuxApproval.Item ||
		approvals[0].OwnerWords != linuxApproval.OwnerWords || approvals[0].Date != linuxApproval.Date {
		t.Fatalf("runner approvals = %+v, want the owner's linux one, then the darwin warn_only one", approvals)
	}
	if vs := CheckBaseRunners(cur, base, approvals); len(vs) != 0 {
		t.Errorf("committed files: got %v, want none", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(cur, base, nil); len(vs) != 12 {
		t.Errorf("without the approvals: got %d violations, want 12 (11 overlays and warn_only)", len(vs))
	}
	if vs := CheckBaseRunners(cur, base, approvals[:1]); len(vs) != 1 {
		t.Errorf("with only the linux approval: got %v, want the darwin warn_only refused", runnerViolations(vs))
	}
}

func TestTheCommittedWarnOnlyApprovalIsTheOwnersPerfA(t *testing.T) {
	_, _, approvals := committedChange(t)
	if len(approvals) != 2 {
		t.Fatalf("runner approvals = %+v, want two", approvals)
	}
	if a := approvals[1]; a.Runner != "darwin" || !a.WarnOnly || a.OwnerWords != "perf a" || a.Date != "2026-12-01" || a.Item != "" || len(a.Scenarios) != 0 {
		t.Errorf("second runner approval = %+v, want exactly darwin, warn_only, \"perf a\", 2026-12-01, no item", a)
	}
	const source = "21 attempts of the perf (ubuntu-26.04) job on bb4c298, ci run 46727112280, attempts 1-21"
	if approvals[0].Source != source || approvals[1].Source != "" {
		t.Errorf("sources = %q and %q, want the ubuntu-26.04 measurements on linux and none on darwin", approvals[0].Source, approvals[1].Source)
	}
}

// The source is documentation: an approval with another source, or none, still allows the same change.
func TestTheSourceBindsNothing(t *testing.T) {
	cur, base := overlayed(2.0, newLinux), overlayed(2.0, nil)
	for _, src := range []string{"", "anything at all"} {
		a := linuxApproval
		a.Source = src
		if vs := CheckBaseRunners(cur, base, []RunnerApproval{a}); len(vs) != 0 {
			t.Errorf("source %q: got %v, want none", src, runnerViolations(vs))
		}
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
	if len(approvals) != 2 {
		t.Fatalf("runner approvals = %+v, want two", approvals)
	}
	for name, ov := range cur.Runners["linux"].Budgets {
		from := int(math.Round(float64(base.Budgets[name].Ms()) * base.CIHeadroom))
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
