package main

import (
	"strings"
	"testing"
)

// A statistic switch must not slip through an overlay: the base's p95 overlay of 5 ms becoming a
// median overlay of 5 ms loosens the ceiling (a median never exceeds the p95 of the same samples),
// and the default's own switch under its approval does not cover it. No approval waives it.
func TestAnOverlayStatisticSwitchP95ToMedianAlwaysFails(t *testing.T) {
	base := overlayed(2.0, map[string]Budget{"a": {P95Ms: 5}, "b": {MedianMs: 28}})
	cur := overlayed(2.0, map[string]Budget{"a": {MedianMs: 5}, "b": {MedianMs: 28}})
	cur.Budgets["a"] = Budget{MedianMs: 25} // the default switched too, under a valid statistic-switch approval
	for name, ap := range map[string][]RunnerApproval{"no approval": nil, "the runner approval": {linuxApproval}} {
		vs := CheckBaseRunners(cur, base, ap)
		if len(vs) != 1 || vs[0].String() != "runners.linux.a: runner statistic switched p95 → median" {
			t.Errorf("%s: got %v, want the switch refused", name, runnerViolations(vs))
		}
	}
	// A switch the other way is judged on the number, like the default's.
	back := overlayed(2.0, map[string]Budget{"a": {P95Ms: 5}, "b": {MedianMs: 28}})
	from := overlayed(2.0, map[string]Budget{"a": {MedianMs: 5}, "b": {MedianMs: 28}})
	if vs := CheckBaseRunners(back, from, nil); len(vs) != 0 {
		t.Errorf("median to p95 at the same number: got %v, want none", runnerViolations(vs))
	}
}

// from_ms is the base's effective ceiling, never cur's: a PR cannot pick the number it is approved from.
func TestFromMsComesFromTheBaseNotFromCur(t *testing.T) {
	base := overlayed(2.0, nil)
	cur := overlayed(2.0, newLinux)
	cur.Budgets["a"] = Budget{P95Ms: 8}     // default lowered: cur's ceiling for a would be 16
	cur.Budgets["b"] = Budget{MedianMs: 20} // and 40 for b
	fromCur := linuxApproval
	fromCur.Scenarios = map[string]RunnerApproved{"a": {FromMs: 16, BudgetMs: 5}, "b": {FromMs: 40, BudgetMs: 28}}
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{fromCur}); len(vs) != 2 {
		t.Errorf("approval computed from cur's defaults: got %v, want both refused", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(cur, base, []RunnerApproval{linuxApproval}); len(vs) != 0 {
		t.Errorf("approval computed from the base: got %v, want none", runnerViolations(vs))
	}
	lowered := overlayed(1.5, newLinux) // cur's headroom lowered: its ceilings would be 15 and 37
	fromHeadroom := linuxApproval
	fromHeadroom.Scenarios = map[string]RunnerApproved{"a": {FromMs: 15, BudgetMs: 5}, "b": {FromMs: 38, BudgetMs: 28}}
	if vs := CheckBaseRunners(lowered, base, []RunnerApproval{fromHeadroom}); len(vs) != 2 {
		t.Errorf("approval computed from cur's headroom: got %v, want both refused", runnerViolations(vs))
	}
}

func TestANewOverlayForAScenarioTheBaseLacksSaysSo(t *testing.T) {
	base := overlayed(2.0, nil)
	cur := overlayed(2.0, map[string]Budget{"c": {P95Ms: 5}})
	cur.Budgets["c"] = Budget{P95Ms: 10}
	vs := CheckBaseRunners(cur, base, nil)
	if len(vs) != 1 || !strings.Contains(vs[0].Message, "the base has no budget for this scenario") || strings.Contains(vs[0].Message, "0ms") {
		t.Errorf("got %v, want the message to say the base has no budget for it, with no 0ms ceiling", runnerViolations(vs))
	}
}
