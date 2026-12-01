package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var selfcheckApproval = Approval{
	Scenario: "hosted-selfcheck", From: "p95", FromMs: 30, To: "median", BudgetMs: 25,
	OwnerWords: "perf median ok", Date: "2026-12-01",
}

func selfcheck(b Budget) Budgets { return mixed("hosted-selfcheck", b) }

const switchViolation = "hosted-selfcheck: statistic switched p95 → median"

func TestApprovedSwitchPasses(t *testing.T) {
	vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{P95Ms: 30}), []Approval{selfcheckApproval})
	if len(vs) != 0 {
		t.Errorf("the owner-approved switch: got %v, want none", vs)
	}
}

func TestNoApprovalRefusesTheSwitch(t *testing.T) {
	for name, ap := range map[string][]Approval{"nil": nil, "empty": {}} {
		vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{P95Ms: 30}), ap)
		if len(vs) != 1 || vs[0].String() != switchViolation {
			t.Errorf("%s: got %v, want [%s]", name, vs, switchViolation)
		}
	}
}

func TestOnlyAnExactApprovalAllowsTheSwitch(t *testing.T) {
	with := func(f func(*Approval)) Approval { a := selfcheckApproval; f(&a); return a }
	for name, a := range map[string]Approval{
		"another scenario": with(func(a *Approval) { a.Scenario = "hosted-post" }),
		"another from":     with(func(a *Approval) { a.From = "median" }),
		"another to":       with(func(a *Approval) { a.To = "p95" }),
		"another budget":   with(func(a *Approval) { a.BudgetMs = 26 }),
		"another from_ms":  with(func(a *Approval) { a.FromMs = 31 }),
		"no from_ms":       with(func(a *Approval) { a.FromMs = 0 }),
		"no words":         with(func(a *Approval) { a.OwnerWords = "" }),
		"blank words":      with(func(a *Approval) { a.OwnerWords = "  " }),
		"no date":          with(func(a *Approval) { a.Date = "" }),
		"malformed date":   with(func(a *Approval) { a.Date = "yesterday" }),
	} {
		vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{P95Ms: 30}), []Approval{a})
		if len(vs) != 1 || vs[0].String() != switchViolation {
			t.Errorf("%s: got %v, want [%s]", name, vs, switchViolation)
		}
	}
}

func TestApprovalDoesNotCoverAnotherBudgetOrScenario(t *testing.T) {
	ap := []Approval{selfcheckApproval}
	if vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 40}), selfcheck(Budget{P95Ms: 30}), ap); len(vs) != 1 {
		t.Errorf("switch to median 40: got %v, want it refused", vs)
	}
	other := Budgets{Runs: 20, CIHeadroom: 2.0, Budgets: map[string]Budget{"hosted-post": {MedianMs: 25}}}
	oldOther := Budgets{Runs: 20, CIHeadroom: 2.0, Budgets: map[string]Budget{"hosted-post": {P95Ms: 30}}}
	if vs := CheckBaseApproved(other, oldOther, ap); len(vs) != 1 {
		t.Errorf("another scenario: got %v, want it refused", vs)
	}
}

// The entry is bound to the base it was given for: p95 30. After the scenario was tightened to a p95
// of 20 and then switched to the median, or switched back at 25, the entry does not apply.
func TestApprovalIsBoundToTheBaseP95(t *testing.T) {
	ap := []Approval{selfcheckApproval}
	for _, from := range []int{20, 25, 31, 100} {
		vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{P95Ms: from}), ap)
		if len(vs) != 1 || vs[0].String() != switchViolation {
			t.Errorf("base p95 %d: got %v, want [%s]", from, vs, switchViolation)
		}
	}
	// median 25, then p95 20, then median 25: each step is judged against its own base.
	if vs := CheckBaseApproved(selfcheck(Budget{P95Ms: 20}), selfcheck(Budget{MedianMs: 25}), ap); len(vs) != 0 {
		t.Fatalf("median 25 to p95 20 is a tightening, got %v", vs)
	}
	if vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{P95Ms: 20}), ap); len(vs) != 1 {
		t.Errorf("p95 20 back to median 25 with the entry: got %v, want it refused", vs)
	}
}

// A raise of a median is refused even when the entry names the very number it was raised to.
func TestApprovalDoesNotWaiveARaisedMedian(t *testing.T) {
	vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{MedianMs: 20}), []Approval{selfcheckApproval})
	if len(vs) != 1 || vs[0].String() != "hosted-selfcheck: budget raised 20ms → 25ms" {
		t.Errorf("got %v, want [hosted-selfcheck: budget raised 20ms → 25ms]", vs)
	}
	// A base median has no p95, so an entry without from_ms (zero) must not match it either.
	loose := selfcheckApproval
	loose.FromMs = 0
	vs = CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{MedianMs: 20}), []Approval{loose})
	if len(vs) != 1 || vs[0].String() != "hosted-selfcheck: budget raised 20ms → 25ms" {
		t.Errorf("entry with no from_ms: got %v, want the raise refused", vs)
	}
}

// Once the base has the median the entry is inert: a raised median is still refused.
func TestApprovalIsInertOnceTheBaseHasTheMedian(t *testing.T) {
	ap := []Approval{selfcheckApproval}
	if vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 25}), selfcheck(Budget{MedianMs: 25}), ap); len(vs) != 0 {
		t.Errorf("unchanged median: got %v, want none", vs)
	}
	vs := CheckBaseApproved(selfcheck(Budget{MedianMs: 30}), selfcheck(Budget{MedianMs: 25}), ap)
	if len(vs) != 1 || vs[0].String() != "hosted-selfcheck: budget raised 25ms → 30ms" {
		t.Errorf("raised median: got %v, want the raise refused", vs)
	}
}

func TestReadApprovals(t *testing.T) {
	dir := t.TempDir()
	if got, err := ReadApprovals(filepath.Join(dir, "none.json")); err != nil || len(got) != 0 {
		t.Errorf("missing file: %v, %v; want none and no error", got, err)
	}
	p := filepath.Join(dir, "a.json")
	body := `{"approvals": [{"scenario": "hosted-selfcheck", "from": "p95", "from_ms": 30, "to": "median", "budget_ms": 25, "owner_words": "perf median ok", "date": "2026-12-01"}]}`
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadApprovals(p); err != nil || len(got) != 1 || got[0] != selfcheckApproval {
		t.Errorf("got %+v, %v; want the entry", got, err)
	}
	if err := os.WriteFile(p, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadApprovals(p); err == nil {
		t.Error("malformed file: no error")
	}
}

func TestRunAcceptsTheApprovedSwitchAgainstTheBase(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.json")
	apPath := filepath.Join(dir, "approvals.json")
	if err := os.WriteFile(basePath, []byte(`{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 30}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ap := `{"approvals": [{"scenario": "x", "from": "p95", "from_ms": 30, "to": "median", "budget_ms": 25, "owner_words": "perf median ok", "date": "2026-12-01"}]}`
	run2 := func(extra ...string) (int, string) {
		stubPause(t, nil)
		var out, errb strings.Builder
		m := &medianPlan{samples: mix(31, 0)}
		args := append([]string{"--budgets", writeBudgets(t, medBudgets), "--base-budgets", basePath}, extra...)
		return runWith(args, &out, &errb, []Scenario{{Name: "x"}}, false, m.measure), out.String()
	}
	if err := os.WriteFile(apPath, []byte(ap), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := run2("--approvals", apPath); code != 0 {
		t.Errorf("approved: exit %d, stdout %q; want 0", code, out)
	}
	if code, out := run2("--approvals", filepath.Join(dir, "missing.json")); code != 1 || !strings.Contains(out, "statistic switched") {
		t.Errorf("no approvals file: exit %d, stdout %q; want 1 naming the switch", code, out)
	}
}

func TestTheCommittedApprovalIsTheSelfcheckSwitch(t *testing.T) {
	got, err := ReadApprovals("../../perf-approvals.json")
	if err != nil || len(got) != 1 || got[0] != selfcheckApproval {
		t.Errorf("perf-approvals.json = %+v, %v; want exactly the owner's hosted-selfcheck approval", got, err)
	}
}
