package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Thresholds decide which metric changes are regressions, warnings, improvements or cap
// warnings. A zero value disables that check.
type Thresholds struct {
	MaxDeltaPct        float64                      // regression when a metric rises by more than this percentage
	WarnDeltaPct       float64                      // warning when a metric rises by more than this percentage, below the regression limit
	ImprovementPct     float64                      // improved when a metric falls by at least this percentage
	CapWarningPct      float64                      // warning when a metric exceeds this percentage of its cap
	CapWarningByMetric map[string]float64           // per metric name: replaces CapWarningPct when set; 0 disables the warning for that metric
	MaxIncrease        map[string]int64             // per metric name: regression when it rises by more than this
	MinIncrease        map[string]int64             // per metric name: percentage rise at or below this is not a regression
	WarnIncrease       map[string]int64             // per metric name: warning when it rises by more than this
	MinDecrease        map[string]int64             // per metric name: improved when it falls by at least this
	Ceilings           map[string]int64             // per metric name: regression when the new value exceeds this
	NetworkCaps        map[string]int64             // per metric name: the network's per-transaction limit; nil when not read
	Overrides          map[string]FunctionOverrides // per function: values that replace the global ones
}

type DiffResult struct {
	FunctionName   string
	Metric         string
	BaselineValue  int64
	NewValue       int64
	Delta          int64
	DeltaPct       float64 // percentage change; 100 as a threshold placeholder when RiseFromZero
	RiseFromZero   bool    // the baseline was 0 and the value rose, so there is no percentage to report
	AbsoluteCapPct float64
	HasCap         bool // the network cap for this metric is known, so AbsoluteCapPct is meaningful
	Regression     bool
	Warning        bool    // a rise above the warning limit that is still below the regression limit
	Improved       bool    // a fall of at least the improvement limit
	BrokenPct      bool    // the percentage limit (MaxDeltaPct) was exceeded
	BrokenAbsolute bool    // the metric's absolute increase limit (MaxIncrease) was exceeded
	BrokenCeiling  bool    // the metric's absolute ceiling (Ceilings) was exceeded
	PctExcused     bool    // the rise was above MaxDeltaPct but at or below the metric's floor (MinIncrease)
	PctLimit       float64 // the percentage limit in force for this run
	FloorLimit     int64   // the noise floor in force for this metric (0 = off)
	AbsLimit       int64   // the absolute increase limit in force for this metric (0 = off)
	CeilingLimit   int64   // the absolute ceiling in force for this metric (0 = off)
	CapLimit       int64   // the network limit for this metric, when known
	CapWarning     bool
	Unavailable    bool // metric missing from the baseline or the new snapshot
	Added          bool // function is not in the baseline; only NewValue and the cap figures apply
	Removed        bool // function is in the baseline but not in the new snapshot; one row, no metric
	Failed         bool // function could not be measured (--keep-going); one row, no metric
	Override       bool // judged with per-function thresholds from --thresholds
	// RemovalAllowed marks a removal named in --allow-removed; RemovalFailed marks a removal that
	// fails the run because --fail-on-removed is set and the name was not allowed. Only the report
	// uses them; the exit code is decided in run.
	RemovalAllowed bool
	RemovalFailed  bool
	// Budget file (#121).
	HasBudget     bool
	BudgetCeiling int64
	BrokenBudget  bool
	// Rename detection by unique fixture_id (#117).
	RenamedFrom string
	RenamedTo   string
	// On a result with RenamedFrom: the old function's value of this metric (set false when unknown).
	RenamedBaseline metricVal
}

func CompareSnapshots(baseline, newSnapshot *Snapshot, thresholds Thresholds) []DiffResult {
	var results []DiffResult

	baselineMap := make(map[string]FunctionCost)
	for _, fn := range baseline.Functions {
		baselineMap[fn.Name] = fn
	}

	inNew := make(map[string]bool)
	for _, newFn := range newSnapshot.Functions {
		inNew[newFn.Name] = true
		baseFn, exists := baselineMap[newFn.Name]
		if !exists {
			results = append(results, addedFunction(newFn, thresholds)...)
			continue
		}
		// MemoryBytes is not compared: current RPCs do not report it, so it would only ever
		// show as unavailable. It is still recorded in snapshots when an RPC provides it.
		results = append(results, compareMetric(newFn.Name, "CPUInstructions", baseFn.CPUInstructions, newFn.CPUInstructions, thresholds))
		results = append(results, compareMetric(newFn.Name, "ReadBytes", baseFn.ReadBytes, newFn.ReadBytes, thresholds))
		results = append(results, compareMetric(newFn.Name, "WriteBytes", baseFn.WriteBytes, newFn.WriteBytes, thresholds))
		results = append(results, compareOptionalMetric(newFn.Name, "ReadEntries", baseFn.ReadEntries, newFn.ReadEntries, thresholds))
		results = append(results, compareOptionalMetric(newFn.Name, "WriteEntries", baseFn.WriteEntries, newFn.WriteEntries, thresholds))
	}

	// Listing functions that disappeared makes a removal or a rename visible.
	for _, baseFn := range baseline.Functions {
		if !inNew[baseFn.Name] {
			results = append(results, DiffResult{FunctionName: baseFn.Name, Removed: true})
		}
	}

	annotateRenames(baseline, newSnapshot, results)
	return results
}

// MetricTotal is the sum of one metric across the functions present in both snapshots. Known
// is false when the metric is unknown in any included function (or when no function is included).
type MetricTotal struct {
	Metric       string
	Known        bool
	Baseline     int64
	New          int64
	Delta        int64
	DeltaPct     float64
	RiseFromZero bool
}

// Totals are the sums over the functions present in both snapshots, excluding added and removed
// ones. They are informational only.
type Totals struct {
	Included int
	Added    int
	Removed  int
	Metrics  []MetricTotal
}

// ComputeTotals sums each metric over the functions present in both snapshots (#112). A metric
// with an unknown value in any of them is marked not reported instead of showing a partial sum.
func ComputeTotals(baseline, newSnapshot *Snapshot) Totals {
	baseMap := make(map[string]FunctionCost, len(baseline.Functions))
	for _, fn := range baseline.Functions {
		baseMap[fn.Name] = fn
	}
	t := Totals{Metrics: make([]MetricTotal, 0, len(limitMetrics))}
	for _, m := range limitMetrics {
		t.Metrics = append(t.Metrics, MetricTotal{Metric: m, Known: true})
	}
	byMetric := make(map[string]*MetricTotal, len(t.Metrics))
	for i := range t.Metrics {
		byMetric[t.Metrics[i].Metric] = &t.Metrics[i]
	}
	inBoth := make(map[string]bool)
	for _, newFn := range newSnapshot.Functions {
		baseFn, ok := baseMap[newFn.Name]
		if !ok {
			t.Added++
			continue
		}
		inBoth[newFn.Name] = true
		t.Included++
		values := map[string][2]*int64{
			"CPUInstructions": {&baseFn.CPUInstructions, &newFn.CPUInstructions},
			"ReadBytes":       {&baseFn.ReadBytes, &newFn.ReadBytes},
			"WriteBytes":      {&baseFn.WriteBytes, &newFn.WriteBytes},
			"ReadEntries":     {baseFn.ReadEntries, newFn.ReadEntries},
			"WriteEntries":    {baseFn.WriteEntries, newFn.WriteEntries},
		}
		for metric, pair := range values {
			mt := byMetric[metric]
			if pair[0] == nil || pair[1] == nil {
				mt.Known = false
				continue
			}
			mt.Baseline += *pair[0]
			mt.New += *pair[1]
		}
	}
	for _, fn := range baseline.Functions {
		if !inBoth[fn.Name] {
			t.Removed++
		}
	}
	// A metric is reported only when every included function had a known value for it, and at
	// least one function was included.
	for i := range t.Metrics {
		mt := &t.Metrics[i]
		if mt.Known { // still true means no function reported it unknown
			mt.Known = t.Included > 0
		}
		if mt.Known {
			mt.Delta = mt.New - mt.Baseline
			if mt.Baseline > 0 {
				mt.DeltaPct = float64(mt.Delta) / float64(mt.Baseline) * 100.0
			} else if mt.Delta > 0 {
				mt.RiseFromZero = true
			}
		}
	}
	return t
}

// FormatTotals renders the --totals section: one row per metric, or not reported when unknown.
func FormatTotals(t Totals) string {
	var b strings.Builder
	noun := "functions"
	if t.Included == 1 {
		noun = "function"
	}
	fmt.Fprintf(&b, "\nTotals across %d %s present in both snapshots (%d new and %d removed excluded; informational, never fails the run):\n\n", t.Included, noun, t.Added, t.Removed)
	b.WriteString("| Metric | Baseline | New | Delta | % Change |\n")
	b.WriteString("|--------|----------|-----|-------|----------|\n")
	for _, m := range t.Metrics {
		if !m.Known {
			fmt.Fprintf(&b, "| %s | n/a | n/a | n/a | n/a |\n", m.Metric)
			continue
		}
		pct := fmt.Sprintf("%.2f%%", m.DeltaPct)
		if m.RiseFromZero {
			pct = "from 0"
		}
		delta := formatCount(m.Delta)
		if m.Delta > 0 {
			delta = "+" + delta
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", m.Metric, formatCount(m.Baseline), formatCount(m.New), delta, pct)
	}
	return b.String()
}

// annotateRenames matches removed and added functions that share a non-empty fixture_id
// occurring once in each snapshot (#117). Informational only.
func annotateRenames(baseline, newSnapshot *Snapshot, results []DiffResult) {
	baseByFixture := make(map[string][]FunctionCost)
	for _, fn := range baseline.Functions {
		if fn.FixtureID != "" {
			baseByFixture[fn.FixtureID] = append(baseByFixture[fn.FixtureID], fn)
		}
	}
	newByFixture := make(map[string][]FunctionCost)
	for _, fn := range newSnapshot.Functions {
		if fn.FixtureID != "" {
			newByFixture[fn.FixtureID] = append(newByFixture[fn.FixtureID], fn)
		}
	}
	newNames := make(map[string]bool, len(newSnapshot.Functions))
	for _, fn := range newSnapshot.Functions {
		newNames[fn.Name] = true
	}
	baseNames := make(map[string]bool, len(baseline.Functions))
	for _, fn := range baseline.Functions {
		baseNames[fn.Name] = true
	}

	oldByName := make(map[string]FunctionCost, len(baseline.Functions))
	for _, fn := range baseline.Functions {
		oldByName[fn.Name] = fn
	}
	oldToNew := make(map[string]string)
	newToOld := make(map[string]string)
	for fid, newList := range newByFixture {
		baseList := baseByFixture[fid]
		if len(newList) != 1 || len(baseList) != 1 {
			continue
		}
		oldFn := baseList[0]
		newFn := newList[0]
		if oldFn.Name != newFn.Name && !newNames[oldFn.Name] && !baseNames[newFn.Name] {
			oldToNew[oldFn.Name] = newFn.Name
			newToOld[newFn.Name] = oldFn.Name
		}
	}
	if len(oldToNew) == 0 {
		return
	}
	for i := range results {
		if results[i].Removed {
			if to, ok := oldToNew[results[i].FunctionName]; ok {
				results[i].RenamedTo = to
			}
		} else if results[i].Added {
			if from, ok := newToOld[results[i].FunctionName]; ok {
				results[i].RenamedFrom = from
				results[i].RenamedBaseline = metricOf(oldByName[from], results[i].Metric)
			}
		}
	}
}

// addedFunction reports a function that has no baseline: its values and cap usage, never a
// regression, since there is nothing to compare against.
func addedFunction(fn FunctionCost, thresholds Thresholds) []DiffResult {
	effective, overridden := thresholds.forFunction(fn.Name)
	values := []struct {
		metric string
		value  *int64
	}{
		{"CPUInstructions", &fn.CPUInstructions},
		{"ReadBytes", &fn.ReadBytes},
		{"WriteBytes", &fn.WriteBytes},
		{"ReadEntries", fn.ReadEntries},
		{"WriteEntries", fn.WriteEntries},
	}

	results := make([]DiffResult, 0, len(values))
	for _, v := range values {
		if v.value == nil {
			results = append(results, DiffResult{FunctionName: fn.Name, Metric: v.metric, Added: true, Unavailable: true, Override: overridden})
			continue
		}
		capPct, hasCap, capWarning := capUsage(v.metric, *v.value, effective)
		ceilingLimit := effective.Ceilings[v.metric]
		brokenCeiling := ceilingLimit > 0 && *v.value > ceilingLimit
		results = append(results, DiffResult{
			FunctionName:   fn.Name,
			Metric:         v.metric,
			NewValue:       *v.value,
			AbsoluteCapPct: capPct,
			HasCap:         hasCap,
			Regression:     brokenCeiling,
			BrokenCeiling:  brokenCeiling,
			CeilingLimit:   ceilingLimit,
			CapLimit:       thresholds.NetworkCaps[v.metric],
			CapWarning:     capWarning,
			Added:          true,
			Override:       overridden,
		})
	}
	return results
}

func compareOptionalMetric(funcName, metric string, baseVal, newVal *int64, thresholds Thresholds) DiffResult {
	if baseVal == nil || newVal == nil {
		_, overridden := thresholds.forFunction(funcName)
		return DiffResult{FunctionName: funcName, Metric: metric, Unavailable: true, Override: overridden}
	}
	return compareMetric(funcName, metric, *baseVal, *newVal, thresholds)
}

func compareMetric(funcName, metric string, baseVal, newVal int64, thresholds Thresholds) DiffResult {
	effective, overridden := thresholds.forFunction(funcName)
	delta := newVal - baseVal
	var deltaPct float64
	riseFromZero := false
	if baseVal > 0 {
		deltaPct = (float64(delta) / float64(baseVal)) * 100.0
	} else if delta > 0 {
		// A rise from zero exceeds any positive threshold. The 100 only drives that check; the
		// report shows "from 0" instead of it.
		deltaPct = 100.0
		riseFromZero = true
	}

	brokenPct := effective.MaxDeltaPct > 0 && deltaPct > effective.MaxDeltaPct
	floorLimit := effective.MinIncrease[metric]
	excused := false
	if brokenPct && floorLimit > 0 && delta <= floorLimit {
		// A rise at or below the floor is too small to judge by percentage. The absolute limit
		// still applies below.
		brokenPct, excused = false, true
	}
	absLimit := effective.MaxIncrease[metric]
	brokenAbsolute := absLimit > 0 && delta > absLimit
	ceilingLimit := effective.Ceilings[metric]
	brokenCeiling := ceilingLimit > 0 && newVal > ceilingLimit
	regression := brokenPct || brokenAbsolute || brokenCeiling

	warning := false
	if !regression && delta > 0 {
		if effective.WarnDeltaPct > 0 && deltaPct > effective.WarnDeltaPct {
			warning = true
		}
		if limit := effective.WarnIncrease[metric]; limit > 0 && delta > limit {
			warning = true
		}
	}

	improved := false
	if delta < 0 {
		if effective.ImprovementPct > 0 && deltaPct <= -effective.ImprovementPct {
			improved = true
		}
		if limit := effective.MinDecrease[metric]; limit > 0 && -delta >= limit {
			improved = true
		}
	}

	absCapPct, hasCap, capWarning := capUsage(metric, newVal, effective)

	return DiffResult{
		FunctionName:   funcName,
		Metric:         metric,
		BaselineValue:  baseVal,
		NewValue:       newVal,
		Delta:          delta,
		DeltaPct:       deltaPct,
		RiseFromZero:   riseFromZero,
		AbsoluteCapPct: absCapPct,
		HasCap:         hasCap,
		Regression:     regression,
		Warning:        warning,
		Improved:       improved,
		BrokenPct:      brokenPct,
		BrokenAbsolute: brokenAbsolute,
		BrokenCeiling:  brokenCeiling,
		PctExcused:     excused,
		PctLimit:       effective.MaxDeltaPct,
		FloorLimit:     floorLimit,
		AbsLimit:       absLimit,
		CeilingLimit:   ceilingLimit,
		CapLimit:       thresholds.NetworkCaps[metric],
		CapWarning:     capWarning,
		Override:       overridden,
	}
}

// capUsage returns value as a percentage of the metric's network cap, whether that cap is known,
// and whether the percentage is high enough to warn about.
func capUsage(metric string, value int64, thresholds Thresholds) (pct float64, hasCap, warning bool) {
	capLimit := thresholds.NetworkCaps[metric]
	if capLimit <= 0 {
		return 0, false, false
	}
	pct = (float64(value) / float64(capLimit)) * 100.0
	threshold := thresholds.CapWarningThreshold(metric)
	return pct, true, threshold > 0 && pct > threshold
}

// CapWarningThreshold returns the cap warning percentage in force for a metric: its
// --cap-warning override when set, otherwise --cap-warning-pct. 0 means the warning is off.
func (t Thresholds) CapWarningThreshold(metric string) float64 {
	if v, ok := t.CapWarningByMetric[metric]; ok {
		return v
	}
	return t.CapWarningPct
}

// pctOfNetworkCap is the highest share of any metric's per-transaction cap that fn uses: how
// close it is to the limit that would make the transaction fail.
func pctOfNetworkCap(fn FunctionCost, caps map[string]int64) float64 {
	values := map[string]*int64{
		"CPUInstructions": &fn.CPUInstructions,
		"ReadBytes":       &fn.ReadBytes,
		"WriteBytes":      &fn.WriteBytes,
		"ReadEntries":     fn.ReadEntries,
		"WriteEntries":    fn.WriteEntries,
	}
	var highest float64
	for metric, v := range values {
		if v == nil || caps[metric] <= 0 {
			continue
		}
		highest = max(highest, float64(*v)/float64(caps[metric])*100.0)
	}
	return highest
}

// formatCapPct renders the % of Cap column: n/a when the network cap was not read.
func formatCapPct(res DiffResult) string {
	if !res.HasCap {
		return "n/a"
	}
	return fmt.Sprintf("%.2f%%", res.AbsoluteCapPct)
}

// formatChangePct renders the % Change column: "from 0" when the baseline was zero, since a
// percentage of zero is undefined.
func formatChangePct(res DiffResult) string {
	if res.RiseFromZero {
		return "from 0"
	}
	return fmt.Sprintf("%.2f%%", res.DeltaPct)
}

// cellEscaper makes text safe inside a Markdown table cell. Function names come from the fixture,
// which a pull request can edit, and the report is posted as a PR comment: a "|" or a line break
// would split the row, and HTML or link syntax would render, so a name could fake rows, badges
// or images. GitHub also turns @user, @org/team, #123, GH-123 and bare URLs into mentions and
// links, and a mention notifies that person from the project's bot. HTML entities do not stop
// that, since GitHub decodes them first, so the character that starts each one goes inside a
// <span>; checked with GitHub's Markdown API (POST /markdown, gfm), where none of them links.
// Plain names are unchanged.
var cellEscaper = strings.NewReplacer(
	"\\", "\\\\",
	"|", "\\|",
	"`", "\\`",
	"[", "\\[",
	"]", "\\]",
	"@", "<span>@</span>",
	"#", "<span>#</span>",
	"://", "<span>:</span>//",
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	"\r\n", " ",
	"\r", " ",
	"\n", " ",
)

// ghReference and wwwLink match the autolinks that ignore case: GH-123 and www.example.com.
var (
	ghReference = regexp.MustCompile(`(?i)\b(gh)-([0-9])`)
	wwwLink     = regexp.MustCompile(`(?i)\b(www)\.`)
)

// escapeCell returns s escaped for a Markdown table cell (see cellEscaper).
func escapeCell(s string) string {
	s = cellEscaper.Replace(s)
	s = ghReference.ReplaceAllString(s, "$1<span>-</span>$2")
	return wwwLink.ReplaceAllString(s, "$1<span>.</span>")
}

// metricLimitFlag maps each metric to the flag that sets its absolute increase limit.
var metricLimitFlag = map[string]string{
	"CPUInstructions": "--max-cpu-increase",
	"ReadBytes":       "--max-read-bytes-increase",
	"WriteBytes":      "--max-write-bytes-increase",
	"ReadEntries":     "--max-read-entries-increase",
	"WriteEntries":    "--max-write-entries-increase",
}

// metricFloorFlag maps each metric to the flag that sets its percentage noise floor.
var metricFloorFlag = map[string]string{
	"CPUInstructions": "--min-cpu-increase",
	"ReadBytes":       "--min-read-bytes-increase",
	"WriteBytes":      "--min-write-bytes-increase",
	"ReadEntries":     "--min-read-entries-increase",
	"WriteEntries":    "--min-write-entries-increase",
}

// metricCeilingFlag maps each metric to the flag that sets its absolute ceiling.
var metricCeilingFlag = map[string]string{
	"CPUInstructions": "--ceiling-cpu",
	"ReadBytes":       "--ceiling-read-bytes",
	"WriteBytes":      "--ceiling-write-bytes",
	"ReadEntries":     "--ceiling-read-entries",
	"WriteEntries":    "--ceiling-write-entries",
}

// formatCount renders an integer with thousands separators, for example 157432 as 157,432.
func formatCount(n int64) string {
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return sign + b.String()
}

// regressionReasons lists every limit a row broke, in the words of the flags.
func regressionReasons(res DiffResult) []string {
	var reasons []string
	if res.BrokenPct {
		if res.RiseFromZero {
			reasons = append(reasons, fmt.Sprintf("rose from 0, above --max-delta-pct %s%%", strconv.FormatFloat(res.PctLimit, 'f', -1, 64)))
		} else {
			reasons = append(reasons, fmt.Sprintf("+%.2f%% > %s%% (--max-delta-pct)", res.DeltaPct, strconv.FormatFloat(res.PctLimit, 'f', -1, 64)))
		}
	}
	if res.BrokenAbsolute {
		flag := metricLimitFlag[res.Metric]
		reasons = append(reasons, fmt.Sprintf("+%s > %s (%s)", formatCount(res.Delta), formatCount(res.AbsLimit), flag))
	}
	if res.BrokenBudget {
		reasons = append(reasons, fmt.Sprintf("%s > %s (--budget)", formatCount(res.NewValue), formatCount(res.BudgetCeiling)))
	}
	if res.BrokenCeiling {
		flag := metricCeilingFlag[res.Metric]
		reasons = append(reasons, fmt.Sprintf("%s > %s (%s)", formatCount(res.NewValue), formatCount(res.CeilingLimit), flag))
	}
	return reasons
}

// FormatReasons renders the lines under the table that explain every regression and every cap
// warning, naming the limit that was broken or is close. Rows whose percentage rise was excused by
// a noise floor are listed too, so nobody thinks the check was skipped. It returns "" when there
// is nothing to say.
func FormatReasons(results []DiffResult, thresholds Thresholds) string {
	var regressions, excused, warnings strings.Builder
	for _, res := range results {
		reasons := regressionReasons(res)
		if len(reasons) == 0 {
			continue
		}
		fmt.Fprintf(&regressions, "- %s %s: %s\n", escapeCell(res.FunctionName), res.Metric, strings.Join(reasons, "; "))
	}
	for _, res := range results {
		if !res.PctExcused {
			continue
		}
		fmt.Fprintf(&excused, "- %s %s: +%s is at or below the floor %s (%s); the percentage limit was not applied\n",
			escapeCell(res.FunctionName), res.Metric, formatCount(res.Delta), formatCount(res.FloorLimit), metricFloorFlag[res.Metric])
	}
	for _, res := range results {
		if !res.CapWarning {
			continue
		}
		room := res.CapLimit - res.NewValue
		if room < 0 {
			room = 0
		}
		threshold := thresholds.CapWarningThreshold(res.Metric)
		flag := "--cap-warning-pct"
		if _, ok := thresholds.CapWarningByMetric[res.Metric]; ok {
			flag = "--cap-warning " + res.Metric
		}
		fmt.Fprintf(&warnings, "- %s %s: %s of %s (%.2f%%), %s left before the network limit (%s %s%%)\n",
			escapeCell(res.FunctionName), res.Metric, formatCount(res.NewValue), formatCount(res.CapLimit), res.AbsoluteCapPct, formatCount(room),
			flag, strconv.FormatFloat(threshold, 'f', -1, 64))
	}
	var b strings.Builder
	if regressions.Len() > 0 {
		b.WriteString("\nRegression reasons:\n")
		b.WriteString(regressions.String())
	}
	if excused.Len() > 0 {
		b.WriteString("\nSmall rises excused by floors:\n")
		b.WriteString(excused.String())
	}
	if warnings.Len() > 0 {
		b.WriteString("\nCap warnings:\n")
		b.WriteString(warnings.String())
	}
	return b.String()
}

// FormatLimits renders the one-line summary of every limit that was in force for this run.
func FormatLimits(thresholds Thresholds, failOnCapWarning bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nLimits in force: --max-delta-pct %s%%", strconv.FormatFloat(thresholds.MaxDeltaPct, 'f', -1, 64))
	for _, metric := range []string{"CPUInstructions", "ReadBytes", "WriteBytes", "ReadEntries", "WriteEntries"} {
		if limit := thresholds.MaxIncrease[metric]; limit > 0 {
			fmt.Fprintf(&b, ", %s %s", metricLimitFlag[metric], formatCount(limit))
		} else {
			fmt.Fprintf(&b, ", %s off", metricLimitFlag[metric])
		}
		if floor := thresholds.MinIncrease[metric]; floor > 0 {
			fmt.Fprintf(&b, ", %s %s", metricFloorFlag[metric], formatCount(floor))
		}
	}
	for _, metric := range []string{"CPUInstructions", "ReadBytes", "WriteBytes", "ReadEntries", "WriteEntries"} {
		if limit := thresholds.Ceilings[metric]; limit > 0 {
			fmt.Fprintf(&b, ", %s %s", metricCeilingFlag[metric], formatCount(limit))
		}
	}
	if thresholds.CapWarningPct > 0 {
		fmt.Fprintf(&b, ", --cap-warning-pct %s%%", strconv.FormatFloat(thresholds.CapWarningPct, 'f', -1, 64))
	} else {
		b.WriteString(", --cap-warning-pct off")
	}
	for _, metric := range limitMetrics {
		if v, ok := thresholds.CapWarningByMetric[metric]; ok {
			fmt.Fprintf(&b, ", --cap-warning %s %s%%", metric, strconv.FormatFloat(v, 'f', -1, 64))
		}
	}
	if failOnCapWarning {
		b.WriteString(", --fail-on-cap-warning on.\n")
	} else {
		b.WriteString(", --fail-on-cap-warning off.\n")
	}
	return b.String()
}

// statusPart is one status word with its emoji form and its plain ASCII form. Every status text
// core prints is defined here once and used by both report formatters.
type statusPart struct{ emoji, ascii string }

func (p statusPart) render(ascii bool) string {
	if ascii {
		return p.ascii
	}
	return p.emoji
}

var (
	statusOK             = statusPart{"✅ OK", "OK"}
	statusExcused        = statusPart{"✅ OK (within floor)", "OK (within floor)"}
	statusRegression     = statusPart{"❌ REGRESSION", "REGRESSION"}
	statusWarning        = statusPart{"⚠️ WARNING", "WARNING"}
	statusImproved       = statusPart{"📉 IMPROVED", "IMPROVED"}
	statusCapWarning     = statusPart{"⚠️ CAP WARNING", "CAP WARNING"}
	statusNew            = statusPart{"🆕 NEW", "NEW"}
	statusRemoved        = statusPart{"🗑️ REMOVED", "REMOVED"}
	statusRemovedAllowed = statusPart{"🗑️ REMOVED (allowed)", "REMOVED (allowed)"}
	statusRemovedFailed  = statusPart{"❌ REMOVED", "REMOVED (failing)"}
	statusNotReported    = statusPart{"➖ NOT REPORTED", "NOT REPORTED"}
	statusNotMeasured    = statusPart{"❗ NOT MEASURED", "NOT MEASURED"}
	statusDash           = statusPart{"—", "-"}
	statusRan            = statusPart{"✅ RAN", "RAN"}
	statusFailed         = statusPart{"❌ FAILED", "FAILED"}
	statusNotRun         = statusPart{"➖ NOT RUN", "NOT RUN"}
	overrideMark         = statusPart{"†", "*"}
	summarySeparator     = statusPart{" · ", ", "}
)

// joinStatus joins status parts with " & ", in the order given.
func joinStatus(ascii bool, parts ...statusPart) string {
	rendered := make([]string, len(parts))
	for i, p := range parts {
		rendered[i] = p.render(ascii)
	}
	return strings.Join(rendered, " & ")
}

// rowStatus returns the status parts for a compared row. A regression wins over a warning, and a
// warning wins over an improvement; a cap warning is always appended when present.
func rowStatus(res DiffResult) []statusPart {
	var parts []statusPart
	switch {
	case res.Regression:
		parts = append(parts, statusRegression)
	case res.Warning:
		parts = append(parts, statusWarning)
	case res.Improved:
		parts = append(parts, statusImproved)
	case res.PctExcused:
		parts = append(parts, statusExcused)
	}
	if res.CapWarning {
		parts = append(parts, statusCapWarning)
	}
	if len(parts) == 0 {
		parts = append(parts, statusOK)
	}
	return parts
}

// diffStatusParts returns the parts of the Status cell of a result.
func diffStatusParts(res DiffResult) []statusPart {
	switch {
	case res.Removed:
		switch {
		case res.RemovalFailed:
			return []statusPart{statusRemovedFailed}
		case res.RemovalAllowed:
			return []statusPart{statusRemovedAllowed}
		}
		return []statusPart{statusRemoved}
	case res.Failed:
		return []statusPart{statusNotMeasured}
	case res.Unavailable:
		return []statusPart{statusNotReported}
	case res.Added:
		var parts []statusPart
		if res.Regression {
			parts = append(parts, statusNew, statusRegression)
		} else {
			parts = append(parts, statusNew)
		}
		if res.CapWarning {
			parts = append(parts, statusCapWarning)
		}
		return parts
	}
	return rowStatus(res)
}

// diffStatus returns the Status cell of a result.
func diffStatus(res DiffResult, ascii bool) string {
	s := joinStatus(ascii, diffStatusParts(res)...)
	if res.BrokenBudget {
		s += fmt.Sprintf(" (over budget: %s)", formatCount(res.BudgetCeiling))
	}
	return s
}

// unchanged reports whether a row needs no attention: it is folded away in the report.
func unchanged(res DiffResult) bool {
	parts := diffStatusParts(res)
	return len(parts) == 1 && parts[0] == statusOK
}

// improvedFunctions returns the number of distinct functions with at least one improved metric.
// Removed and not-reported rows can never be improved.
func improvedFunctions(results []DiffResult) int {
	seen := make(map[string]bool)
	for _, r := range results {
		if r.Improved && !r.Removed && !r.Unavailable && !r.Added && !r.Failed {
			seen[r.FunctionName] = true
		}
	}
	return len(seen)
}

// asciiEscape returns s with every rune above 127 written as a \uXXXX or \UXXXXXXXX escape, so
// the text contains only ASCII bytes and stays distinguishable. \uXXXX is documented in README.
func asciiEscape(s string) string {
	ascii := true
	for _, r := range s {
		if r > 127 {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 128:
			b.WriteRune(r)
		case r <= 0xFFFF:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	return b.String()
}

// asciiWriter turns every non-ASCII rune written through it into a \uXXXX escape. It is used for
// stdout and stderr in --ascii mode, so data such as a network name or an RPC error is safe too.
type asciiWriter struct {
	w interface{ Write([]byte) (int, error) }
}

func (a asciiWriter) Write(p []byte) (int, error) {
	if _, err := fmt.Fprint(a.w, asciiEscape(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// tableCell renders one cell: Markdown-escaped, and ASCII-escaped when ascii is on.
func tableCell(s string, ascii bool) string {
	c := escapeCell(s)
	if ascii {
		c = asciiEscape(c)
	}
	return c
}

// renderTable renders a Markdown table. With ascii false it produces the same bytes as the
// original formatter (cells joined by " | "). With ascii true every column is padded to its widest
// cell, so the table also lines up when read as plain text.
func renderTable(b *strings.Builder, header []string, rows [][]string, defaultSeparator string, ascii bool) {
	if !ascii {
		b.WriteString("| " + strings.Join(header, " | ") + " |\n")
		b.WriteString(defaultSeparator)
		for _, row := range rows {
			b.WriteString("| " + strings.Join(row, " | ") + " |\n")
		}
		return
	}

	widths := make([]int, len(header))
	for i, cell := range header {
		widths[i] = len([]rune(cell))
	}
	for _, row := range rows {
		for i, cell := range row {
			if n := len([]rune(cell)); n > widths[i] {
				widths[i] = n
			}
		}
	}
	writeRow := func(cells []string) {
		b.WriteString("|")
		for i, cell := range cells {
			pad := widths[i] - len([]rune(cell))
			b.WriteString(" " + cell + strings.Repeat(" ", pad) + " |")
		}
		b.WriteString("\n")
	}
	writeRow(header)
	b.WriteString("|")
	for _, w := range widths {
		b.WriteString(strings.Repeat("-", w+2) + "|")
	}
	b.WriteString("\n")
	for _, row := range rows {
		writeRow(row)
	}
}

var diffTableHeader = []string{"Function", "Metric", "Baseline", "New", "Delta", "% Change", "% of Cap", "Status"}

const diffTableDivider = "|----------|--------|----------|-----|-------|----------|----------|--------|\n"

// writeDiffTable writes the table header and one row per result, in order. A function judged
// with --thresholds overrides is marked with † (* in ASCII mode).
func writeDiffTable(b *strings.Builder, results []DiffResult, ascii bool) {
	rows := make([][]string, 0, len(results))
	for _, res := range results {
		name := tableCell(res.FunctionName, ascii)
		if res.Override {
			name += overrideMark.render(ascii)
		}
		status := diffStatus(res, ascii)
		switch {
		case res.Removed, res.Failed:
			rows = append(rows, []string{name, statusDash.render(ascii), "n/a", "n/a", "n/a", "n/a", "n/a", status})
		case res.Unavailable:
			rows = append(rows, []string{name, tableCell(res.Metric, ascii), "n/a", "n/a", "n/a", "n/a", "n/a", status})
		case res.Added:
			rows = append(rows, []string{name, tableCell(res.Metric, ascii), "n/a", fmt.Sprint(res.NewValue), "n/a", "n/a", formatCapPct(res), status})
		default:
			rows = append(rows, []string{
				name, tableCell(res.Metric, ascii), fmt.Sprint(res.BaselineValue), fmt.Sprint(res.NewValue), fmt.Sprint(res.Delta),
				formatChangePct(res), formatCapPct(res), status,
			})
		}
	}
	renderTable(b, diffTableHeader, rows, diffTableDivider, ascii)
}

// summarizeDiffs counts functions (not rows) by their highest-priority status: regressed, not
// measured, warning, cap warning, new, removed, not reported, improved, unchanged. Only non-zero
// categories are listed.
func summarizeDiffs(results []DiffResult, ascii bool) string {
	type flags struct{ regressed, failed, warning, capWarning, added, removed, notReported, improved bool }
	byFunction := map[string]*flags{}
	var order []string
	for _, r := range results {
		f := byFunction[r.FunctionName]
		if f == nil {
			f = &flags{}
			byFunction[r.FunctionName] = f
			order = append(order, r.FunctionName)
		}
		switch {
		case r.Removed:
			f.removed = true
		case r.Failed:
			f.failed = true
		case r.Added:
			f.added = true
		case r.Regression:
			f.regressed = true
		case r.Warning:
			f.warning = true
		case r.CapWarning:
			f.capWarning = true
		case r.Unavailable:
			f.notReported = true
		case r.Improved:
			f.improved = true
		}
		if r.CapWarning && !r.Removed && !r.Failed && !r.Added {
			f.capWarning = true
		}
	}
	var regressed, failed, warnings, capWarnings, added, removed, notReported, improved, same int
	for _, name := range order {
		f := byFunction[name]
		switch {
		case f.regressed:
			regressed++
		case f.failed:
			failed++
		case f.warning:
			warnings++
		case f.capWarning:
			capWarnings++
		case f.added:
			added++
		case f.removed:
			removed++
		case f.notReported:
			notReported++
		case f.improved:
			improved++
		default:
			same++
		}
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	var parts []string
	for _, c := range []struct {
		n         int
		one, many string
	}{
		{regressed, "regressed", "regressed"},
		{failed, "not measured", "not measured"},
		{warnings, "warning", "warnings"},
		{capWarnings, "cap warning", "cap warnings"},
		{added, "new", "new"},
		{removed, "removed", "removed"},
		{notReported, "not reported", "not reported"},
		{improved, "improved", "improved"},
		{same, "unchanged", "unchanged"},
	} {
		if c.n > 0 {
			parts = append(parts, plural(c.n, c.one, c.many))
		}
	}
	if len(order)-same == 0 {
		parts = append([]string{"No changes"}, parts...)
	}
	return fmt.Sprintf("**%s** (%s)", strings.Join(parts, summarySeparator.render(ascii)), plural(len(order), "function", "functions"))
}

// FormatDiffs renders the report with a summary line, attention rows in the main table and
// unchanged rows folded into a <details> block.
func FormatDiffs(results []DiffResult) string {
	return formatDiffs(results, false, false)
}

// formatCompactDiffs renders one row per function in first-seen order with each metric's new value
// and change, plus the worst status across all metrics of that function.
func formatCompactDiffs(results []DiffResult, ascii bool) string {
	var order []string
	byFunc := make(map[string][]DiffResult)
	for _, res := range results {
		if _, seen := byFunc[res.FunctionName]; !seen {
			order = append(order, res.FunctionName)
		}
		byFunc[res.FunctionName] = append(byFunc[res.FunctionName], res)
	}

	header := []string{"Function", "CPU", "Read Bytes", "Write Bytes", "Read Entries", "Write Entries", "Status"}
	const separator = "|----------|-----|------------|-------------|--------------|---------------|--------|\n"
	metrics := []string{"CPUInstructions", "ReadBytes", "WriteBytes", "ReadEntries", "WriteEntries"}
	dash := statusDash.render(ascii)

	rows := make([][]string, 0, len(order))
	for _, fn := range order {
		group := byFunc[fn]
		fnCell := "`" + tableCell(fn, ascii) + "`"

		if len(group) == 1 && (group[0].Removed || group[0].Failed) {
			rows = append(rows, []string{fnCell, dash, dash, dash, dash, dash, diffStatus(group[0], ascii)})
			continue
		}

		byMetric := make(map[string]DiffResult, len(group))
		for _, r := range group {
			byMetric[r.Metric] = r
		}

		cells := make([]string, len(metrics))
		for i, m := range metrics {
			r, ok := byMetric[m]
			if !ok || r.Unavailable {
				cells[i] = dash
				continue
			}
			val := formatCount(r.NewValue)
			switch {
			case r.Added:
				cells[i] = val
			case r.RiseFromZero:
				cells[i] = val + " (from 0)"
			default:
				cells[i] = fmt.Sprintf("%s (%+.1f%%)", val, r.DeltaPct)
			}
		}

		status := compactGroupStatus(group, ascii)
		rows = append(rows, []string{fnCell, cells[0], cells[1], cells[2], cells[3], cells[4], status})
	}

	var b strings.Builder
	renderTable(&b, header, rows, separator, ascii)
	return b.String()
}

func compactGroupStatus(group []DiffResult, ascii bool) string {
	var hasReg, hasWarn, hasCapWarn, hasAdded, hasImproved, hasAvailable, hasOverride bool
	for _, r := range group {
		if r.Override {
			hasOverride = true
		}
		if r.Unavailable {
			continue
		}
		hasAvailable = true
		if r.Regression {
			hasReg = true
		}
		if r.Warning {
			hasWarn = true
		}
		if r.CapWarning {
			hasCapWarn = true
		}
		if r.Added {
			hasAdded = true
		}
		if r.Improved {
			hasImproved = true
		}
	}

	var parts []statusPart
	switch {
	case hasReg:
		parts = append(parts, statusRegression)
	case hasWarn:
		parts = append(parts, statusWarning)
	case hasAdded:
		parts = append(parts, statusNew)
	case hasImproved:
		parts = append(parts, statusImproved)
	case !hasAvailable:
		parts = append(parts, statusNotReported)
	}
	if hasCapWarn {
		parts = append(parts, statusCapWarning)
	}
	if len(parts) == 0 {
		parts = append(parts, statusOK)
	}
	s := joinStatus(ascii, parts...)
	if hasOverride {
		s += " " + overrideMark.render(ascii)
	}
	return s
}

// FormatDiffsFull renders the same summary and values as FormatDiffs, with every row in one
// table, for places that do not render <details>.
func FormatDiffsFull(results []DiffResult) string {
	return formatDiffs(results, true, false)
}

// FormatDiffsMode renders the comparison report. With ascii true, statuses are plain words,
// columns are padded to line up, non-ASCII function names are escaped (see asciiEscape) and every
// row is in one table, since plain text has no <details>.
func FormatDiffsMode(results []DiffResult, ascii bool) string {
	return formatDiffs(results, ascii, ascii)
}

func formatDiffs(results []DiffResult, full, ascii bool) string {
	// A strings.Builder appends in place; adding to a string in a loop copied the whole report for
	// every row, which is quadratic in the number of functions.
	var markdown strings.Builder
	markdown.WriteString(summarizeDiffs(results, ascii))
	markdown.WriteString("\n\n")
	if full {
		writeDiffTable(&markdown, results, ascii)
	} else {
		var attention, same []DiffResult
		for _, r := range results {
			if unchanged(r) {
				same = append(same, r)
			} else {
				attention = append(attention, r)
			}
		}
		if len(attention) > 0 {
			writeDiffTable(&markdown, attention, ascii)
		}
		if len(same) > 0 {
			if len(attention) > 0 {
				markdown.WriteString("\n")
			}
			rows := "rows"
			if len(same) == 1 {
				rows = "row"
			}
			fmt.Fprintf(&markdown, "<details>\n<summary>Unchanged (%d %s)</summary>\n\n", len(same), rows)
			writeDiffTable(&markdown, same, ascii)
			markdown.WriteString("\n</details>\n")
		}
	}
	if slices.ContainsFunc(results, func(r DiffResult) bool { return r.Override }) {
		fmt.Fprintf(&markdown, "\n%s Judged with per-function thresholds from --thresholds.\n", overrideMark.render(ascii))
	}
	writeRenameNotes(&markdown, results, ascii)
	return markdown.String()
}

// writeRenameNotes lists each likely rename with the old and new value of every metric side
// by side, since the table shows the two names as one removed and one new function.
func writeRenameNotes(b *strings.Builder, results []DiffResult, ascii bool) {
	var order []string
	values := make(map[string][]string)
	from := make(map[string]string)
	for _, r := range results {
		if r.RenamedFrom == "" {
			continue
		}
		if _, ok := from[r.FunctionName]; !ok {
			order = append(order, r.FunctionName)
			from[r.FunctionName] = r.RenamedFrom
		}
		old, now := "not reported", "not reported"
		if r.RenamedBaseline.set {
			old = formatCount(r.RenamedBaseline.v)
		}
		if !r.Unavailable {
			now = formatCount(r.NewValue)
		}
		values[r.FunctionName] = append(values[r.FunctionName], fmt.Sprintf("%s %s -> %s", r.Metric, old, now))
	}
	if len(order) == 0 {
		return
	}
	b.WriteString("\n### Possible renames (matched by fixture_id)\n\n")
	b.WriteString("Not compared: the exit code treats them as one removed and one new function.\n\n")
	for _, name := range order {
		fmt.Fprintf(b, "- `%s` -> `%s`: %s\n", tableCell(from[name], ascii), tableCell(name, ascii), strings.Join(values[name], ", "))
	}
}

// displayWidth returns terminal display width, accounting for wide/emoji runes.
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r == '\ufe0f' || r == '\ufe0e' {
			continue
		}
		if (r >= 0x1100 && r <= 0x115f) ||
			(r >= 0x2e80 && r <= 0xa4cf) ||
			(r >= 0xac00 && r <= 0xd7a3) ||
			(r >= 0xf900 && r <= 0xfaff) ||
			(r >= 0xfe10 && r <= 0xfe6f) ||
			(r >= 0xff00 && r <= 0xff60) ||
			(r >= 0x1f300 && r <= 0x1faff) ||
			r == '⚠' || r == '✅' || r == '❌' || r == '➖' {
			w += 2
		} else {
			w += 1
		}
	}
	return w
}

// FormatTextDiffs renders an aligned plain-text terminal table with grouped numbers (#107).
func FormatTextDiffs(results []DiffResult) string {
	headers := []string{"Function", "Metric", "Baseline", "New", "Delta", "% Change", "% of Cap", "Status"}
	rightAlign := []bool{false, false, true, true, true, true, true, false}
	rows := make([][]string, 0, len(results))
	for _, res := range results {
		name := res.FunctionName
		if res.Override {
			name += "†"
		}
		status := diffStatus(res, false)
		switch {
		case res.Removed, res.Failed:
			rows = append(rows, []string{name, "—", "n/a", "n/a", "n/a", "n/a", "n/a", status})
		case res.Unavailable:
			rows = append(rows, []string{name, res.Metric, "n/a", "n/a", "n/a", "n/a", "n/a", status})
		case res.Added:
			rows = append(rows, []string{name, res.Metric, "n/a", formatCount(res.NewValue), "n/a", "n/a", formatCapPct(res), status})
		default:
			rows = append(rows, []string{
				name, res.Metric, formatCount(res.BaselineValue), formatCount(res.NewValue),
				formatCount(res.Delta), formatChangePct(res), formatCapPct(res), status,
			})
		}
	}

	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = displayWidth(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if w := displayWidth(cell); w > widths[i] {
				widths[i] = w
			}
		}
	}

	var b strings.Builder
	b.WriteString(summarizeDiffs(results, false))
	b.WriteString("\n\n")
	writeLine := func(cells []string) {
		for i, cell := range cells {
			if i > 0 {
				b.WriteString("  ")
			}
			pad := widths[i] - displayWidth(cell)
			if rightAlign[i] {
				b.WriteString(strings.Repeat(" ", pad) + cell)
			} else {
				b.WriteString(cell + strings.Repeat(" ", pad))
			}
		}
		b.WriteString("\n")
	}
	writeLine(headers)
	seps := make([]string, len(headers))
	for i, w := range widths {
		seps[i] = strings.Repeat("-", w)
	}
	writeLine(seps)
	for _, row := range rows {
		writeLine(row)
	}
	writeRenameNotes(&b, results, false)
	return b.String()
}
