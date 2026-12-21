package main

import (
	"encoding/json"
	"math/rand"
	"sort"
	"testing"
)

// Properties of CompareSnapshots, checked on generated snapshots and thresholds (#184). Each test
// starts from a fixed seed, so a failure repeats exactly; it prints the run and the inputs as JSON.
// The snapshots have at most five functions, so the printed example stays small.

const (
	propertySeed = 184
	propertyRuns = 2000
)

var propertyMetrics = []string{"CPUInstructions", "ReadBytes", "WriteBytes", "ReadEntries", "WriteEntries"}

// genValue is a measured value: often 0 or small, so rises from zero and equal values are common,
// sometimes large.
func genValue(r *rand.Rand) int64 {
	switch r.Intn(4) {
	case 0:
		return 0
	case 1:
		return r.Int63n(10)
	case 2:
		return r.Int63n(1_000_000)
	default:
		return r.Int63n(1 << 40)
	}
}

// genOptional is an entry count, sometimes not reported (nil), as in snapshots written before
// entry counts existed.
func genOptional(r *rand.Rand) *int64 {
	if r.Intn(5) == 0 {
		return nil
	}
	v := genValue(r)
	return &v
}

// genSnapshot has up to five functions with distinct names from a small pool, so two snapshots
// usually share functions and often add or remove one.
func genSnapshot(r *rand.Rand) *Snapshot {
	pool := []string{"a", "b", "c", "d", "e", "f", "g"}
	r.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	s := &Snapshot{SchemaVersion: "2.0", Network: "testnet"}
	for _, name := range pool[:r.Intn(6)] {
		s.Functions = append(s.Functions, FunctionCost{
			Name:            name,
			CPUInstructions: genValue(r),
			ReadBytes:       genValue(r),
			WriteBytes:      genValue(r),
			ReadEntries:     genOptional(r),
			WriteEntries:    genOptional(r),
		})
	}
	return s
}

// genThresholds turns each limit on or leaves it off, with an occasional per-function override.
// Ceilings are absolute limits, so they are only generated where a property allows them.
func genThresholds(r *rand.Rand, withCeilings bool) Thresholds {
	th := Thresholds{MaxIncrease: map[string]int64{}, WarnIncrease: map[string]int64{}, Ceilings: map[string]int64{}, NetworkCaps: testnetCaps()}
	if r.Intn(4) > 0 {
		th.MaxDeltaPct = float64(r.Intn(200)) + r.Float64()
	}
	if r.Intn(2) == 0 {
		th.WarnDeltaPct = float64(r.Intn(50))
	}
	if r.Intn(2) == 0 {
		th.CapWarningPct = float64(r.Intn(100))
	}
	for _, m := range propertyMetrics {
		if r.Intn(3) == 0 {
			th.MaxIncrease[m] = r.Int63n(1_000_000)
		}
		if r.Intn(3) == 0 {
			th.WarnIncrease[m] = r.Int63n(1_000_000)
		}
		if withCeilings && r.Intn(3) == 0 {
			th.Ceilings[m] = genValue(r)
		}
	}
	if r.Intn(3) == 0 {
		pct := float64(r.Intn(100))
		cpu := r.Int63n(1_000_000)
		th.Overrides = map[string]FunctionOverrides{"a": {MaxDeltaPct: &pct, MaxCPUIncrease: &cpu}}
	}
	return th
}

func copySnapshot(s *Snapshot) *Snapshot {
	out := *s
	out.Functions = nil
	for _, fn := range s.Functions {
		c := fn
		if fn.ReadEntries != nil {
			v := *fn.ReadEntries
			c.ReadEntries = &v
		}
		if fn.WriteEntries != nil {
			v := *fn.WriteEntries
			c.WriteEntries = &v
		}
		out.Functions = append(out.Functions, c)
	}
	return &out
}

// metricValue returns a pointer to the metric's value in fn, or nil when it is not reported.
func metricValue(fn *FunctionCost, metric string) *int64 {
	switch metric {
	case "CPUInstructions":
		return &fn.CPUInstructions
	case "ReadBytes":
		return &fn.ReadBytes
	case "WriteBytes":
		return &fn.WriteBytes
	case "ReadEntries":
		return fn.ReadEntries
	case "WriteEntries":
		return fn.WriteEntries
	}
	return nil
}

func regressed(results []DiffResult, name, metric string) bool {
	for _, res := range results {
		if res.FunctionName == name && res.Metric == metric && res.Regression {
			return true
		}
	}
	return false
}

func anyRegression(results []DiffResult) bool {
	for _, res := range results {
		if res.Regression {
			return true
		}
	}
	return false
}

// reportExample prints the failing run and its inputs, small enough to paste into a table test.
func reportExample(t *testing.T, run int, what string, inputs map[string]any) {
	t.Helper()
	data, err := json.MarshalIndent(inputs, "", "  ")
	if err != nil {
		t.Fatalf("seed %d, run %d: %s (inputs could not be printed: %v)", propertySeed, run, what, err)
	}
	t.Fatalf("seed %d, run %d: %s\n%s", propertySeed, run, what, data)
}

// Comparing a snapshot with itself never finds a regression, whatever the relative and absolute
// limits. Ceilings are left out: a value above a ceiling fails even against itself, by design.
func TestPropertyCompareWithItselfFindsNoRegression(t *testing.T) {
	r := rand.New(rand.NewSource(propertySeed))
	for run := 0; run < propertyRuns; run++ {
		snap := genSnapshot(r)
		th := genThresholds(r, false)
		if results := CompareSnapshots(snap, copySnapshot(snap), th); anyRegression(results) {
			reportExample(t, run, "a snapshot compared with itself has a regression", map[string]any{"snapshot": snap, "thresholds": th, "results": results})
		}
	}
}

// Raising one value of a function in the new snapshot never turns a regression into a pass,
// neither for that metric nor for the comparison as a whole.
func TestPropertyRaisingAValueKeepsARegression(t *testing.T) {
	r := rand.New(rand.NewSource(propertySeed))
	checked := 0
	for run := 0; run < propertyRuns; run++ {
		base, next := genSnapshot(r), genSnapshot(r)
		th := genThresholds(r, true)
		before := CompareSnapshots(base, next, th)
		if len(next.Functions) == 0 {
			continue
		}
		raised := copySnapshot(next)
		fn := &raised.Functions[r.Intn(len(raised.Functions))]
		metric := propertyMetrics[r.Intn(len(propertyMetrics))]
		value := metricValue(fn, metric)
		if value == nil {
			continue
		}
		*value += 1 + r.Int63n(1_000_000)
		after := CompareSnapshots(base, raised, th)
		checked++
		inputs := map[string]any{"baseline": base, "new": next, "raised": fn.Name + " " + metric, "thresholds": th}
		if regressed(before, fn.Name, metric) && !regressed(after, fn.Name, metric) {
			reportExample(t, run, "raising "+fn.Name+" "+metric+" turned its regression into a pass", inputs)
		}
		if anyRegression(before) && !anyRegression(after) {
			reportExample(t, run, "raising "+fn.Name+" "+metric+" turned the comparison into a pass", inputs)
		}
	}
	if checked < propertyRuns/2 {
		t.Fatalf("only %d of %d runs raised a value; the generator no longer exercises this property", checked, propertyRuns)
	}
}

// With every threshold off, nothing is a regression, however much a value rises.
func TestPropertyThresholdsOffFindNoRegression(t *testing.T) {
	r := rand.New(rand.NewSource(propertySeed))
	off := Thresholds{NetworkCaps: testnetCaps()}
	for run := 0; run < propertyRuns; run++ {
		base, next := genSnapshot(r), genSnapshot(r)
		if results := CompareSnapshots(base, next, off); anyRegression(results) {
			reportExample(t, run, "a regression with every threshold off", map[string]any{"baseline": base, "new": next, "results": results})
		}
	}
}

// resultKeys lists the results in a fixed order, so two comparisons can be compared as sets.
func resultKeys(t *testing.T, results []DiffResult) []string {
	t.Helper()
	keys := make([]string, 0, len(results))
	for _, res := range results {
		data, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal result: %v", err)
		}
		keys = append(keys, string(data))
	}
	sort.Strings(keys)
	return keys
}

// Every function in either snapshot appears in the results, and the results do not depend on the
// order of the functions in either snapshot.
func TestPropertyEveryFunctionAppearsInAnyOrder(t *testing.T) {
	r := rand.New(rand.NewSource(propertySeed))
	for run := 0; run < propertyRuns; run++ {
		base, next := genSnapshot(r), genSnapshot(r)
		th := genThresholds(r, true)
		results := CompareSnapshots(base, next, th)

		seen := map[string]bool{}
		for _, res := range results {
			seen[res.FunctionName] = true
		}
		inputs := map[string]any{"baseline": base, "new": next, "thresholds": th}
		for _, snap := range []*Snapshot{base, next} {
			for _, fn := range snap.Functions {
				if !seen[fn.Name] {
					reportExample(t, run, "function "+fn.Name+" is missing from the results", inputs)
				}
			}
		}

		shuffledBase, shuffledNext := copySnapshot(base), copySnapshot(next)
		r.Shuffle(len(shuffledBase.Functions), func(i, j int) {
			shuffledBase.Functions[i], shuffledBase.Functions[j] = shuffledBase.Functions[j], shuffledBase.Functions[i]
		})
		r.Shuffle(len(shuffledNext.Functions), func(i, j int) {
			shuffledNext.Functions[i], shuffledNext.Functions[j] = shuffledNext.Functions[j], shuffledNext.Functions[i]
		})
		want, got := resultKeys(t, results), resultKeys(t, CompareSnapshots(shuffledBase, shuffledNext, th))
		if len(want) != len(got) {
			reportExample(t, run, "shuffling the functions changed the number of results", inputs)
		}
		for i := range want {
			if want[i] != got[i] {
				reportExample(t, run, "shuffling the functions changed a result", map[string]any{"baseline": base, "new": next, "thresholds": th, "want": want[i], "got": got[i]})
			}
		}
	}
}
