package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"
)

// Budget is one scenario's wall-time ceiling: a p95, or, for a noisy fsync-bound scenario that
// opts in with median_ms, a median.
type Budget struct {
	P95Ms    int `json:"p95_ms,omitempty"`
	MedianMs int `json:"median_ms,omitempty"`
}

// Median is the middle of the sorted samples. (stub)
func Median(samples []time.Duration) time.Duration { return 0 }

// Budgets is perf-budgets.json (crewkit's schema), plus the binary's size.
type Budgets struct {
	Runs       int               `json:"runs"`
	CIHeadroom float64           `json:"ci_headroom"`
	Budgets    map[string]Budget `json:"budgets"`

	// BinaryBytes is the most the built binary may weigh. Zero means no budget, which only a base
	// file from before the budget has. CI headroom does not apply: the size does not vary by load.
	BinaryBytes int64 `json:"binary_bytes"`
}

// Violation is one failed check, printed as "scenario: message".
type Violation struct {
	Scenario string
	Message  string
}

func (v Violation) String() string { return v.Scenario + ": " + v.Message }

// ReadBudgets loads and validates a budgets file.
func ReadBudgets(path string) (Budgets, error) {
	var b Budgets
	raw, err := os.ReadFile(path)
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	if b.Runs < 1 || b.CIHeadroom < 1 {
		return b, fmt.Errorf("%s: need runs >= 1 and ci_headroom >= 1.0", path)
	}
	if b.BinaryBytes < 0 {
		return b, fmt.Errorf("%s: binary_bytes must be >= 0", path)
	}
	for _, name := range sortedKeys(b.Budgets) {
		if b.Budgets[name].P95Ms <= 0 {
			return b, fmt.Errorf("%s: %s: p95_ms must be > 0", path, name)
		}
	}
	return b, nil
}

// P95 is the nearest-rank 95th percentile: index ceil(0.95*n)-1 of the sorted samples.
func P95(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[(len(s)*95+99)/100-1]
}

// Check compares each scenario's p95 with its budget. Headroom multiplies the
// budget only when ci is true. Scenarios and budgets must match one to one.
func Check(results map[string][]time.Duration, b Budgets, ci bool) []Violation {
	var vs []Violation
	for _, name := range sortedKeys(results) {
		bud, ok := b.Budgets[name]
		if !ok {
			vs = append(vs, Violation{name, "no budget in perf-budgets.json"})
			continue
		}
		limit := limitFor(bud, b, ci)
		note := ""
		if ci {
			note = fmt.Sprintf(" (%dms x %.1f CI headroom)", bud.P95Ms, b.CIHeadroom)
		}
		if p := P95(results[name]); p > limit {
			vs = append(vs, Violation{name, fmt.Sprintf("p95 %s > budget %s%s", ms(p), ms(limit), note)})
		}
	}
	for _, name := range sortedKeys(b.Budgets) {
		if _, ok := results[name]; !ok {
			vs = append(vs, Violation{name, "no scenario for this budget"})
		}
	}
	return vs
}

// limitFor is a budget's ceiling: headroom multiplies it only when ci is true.
func limitFor(bud Budget, b Budgets, ci bool) time.Duration {
	limit := time.Duration(bud.P95Ms) * time.Millisecond
	if ci {
		limit = time.Duration(float64(limit) * b.CIHeadroom)
	}
	return limit
}

// OverBudget reports whether samples' p95 is over the scenario's ceiling. A scenario with no
// budget is not over: Check reports that.
func OverBudget(name string, samples []time.Duration, b Budgets, ci bool) bool {
	bud, ok := b.Budgets[name]
	return ok && P95(samples) > limitFor(bud, b, ci)
}

// WithFirstMiss adds the first measurement's p95 to the violation of each re-measured scenario, so
// the log names both.
func WithFirstMiss(vs []Violation, first map[string]time.Duration) []Violation {
	out := make([]Violation, len(vs))
	for i, v := range vs {
		if p, ok := first[v.Scenario]; ok {
			v.Message += "; first measurement p95 " + ms(p)
		}
		out[i] = v
	}
	return out
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond)) }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// CheckBase fails when cur loosens base: a raised budget, binary_bytes or ci_headroom, fewer
// runs, or a removed budget. Tightening and new scenarios pass.
func CheckBase(cur, base Budgets) []Violation {
	var vs []Violation
	for _, name := range sortedKeys(base.Budgets) {
		now, ok := cur.Budgets[name]
		old := base.Budgets[name].P95Ms
		switch {
		case !ok:
			vs = append(vs, Violation{name, "budget removed"})
		case now.P95Ms > old:
			vs = append(vs, Violation{name, fmt.Sprintf("budget raised %dms → %dms", old, now.P95Ms)})
		}
	}
	if cur.CIHeadroom > base.CIHeadroom {
		vs = append(vs, Violation{"ci_headroom", fmt.Sprintf("raised %.1f → %.1f", base.CIHeadroom, cur.CIHeadroom)})
	}
	if cur.Runs < base.Runs {
		vs = append(vs, Violation{"runs", fmt.Sprintf("lowered %d → %d", base.Runs, cur.Runs)})
	}
	return append(vs, checkBinaryBase(cur, base)...)
}

// CheckSize compares the size of the binary at path with max bytes, and returns the size.
func CheckSize(path string, max int64) ([]Violation, int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if fi.Size() > max {
		return []Violation{{"binary", fmt.Sprintf("%d bytes > budget %d bytes", fi.Size(), max)}}, fi.Size(), nil
	}
	return nil, fi.Size(), nil
}

// checkBinaryBase fails a size budget the base had that cur raised or removed.
func checkBinaryBase(cur, base Budgets) []Violation {
	switch {
	case base.BinaryBytes == 0:
		return nil
	case cur.BinaryBytes == 0:
		return []Violation{{"binary_bytes", "budget removed"}}
	case cur.BinaryBytes > base.BinaryBytes:
		return []Violation{{"binary_bytes", fmt.Sprintf("budget raised %d → %d bytes", base.BinaryBytes, cur.BinaryBytes)}}
	}
	return nil
}
