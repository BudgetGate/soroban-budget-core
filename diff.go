package main

import (
	"fmt"
	"strings"
)

// Thresholds decide which metric changes are regressions or cap warnings. A zero value
// disables that check.
type Thresholds struct {
	MaxDeltaPct   float64          // regression when a metric rises by more than this percentage
	CapWarningPct float64          // warning when a metric exceeds this percentage of its cap
	MaxIncrease   map[string]int64 // per metric name: regression when it rises by more than this
	NetworkCaps   map[string]int64 // per metric name: the network's per-transaction limit; nil when not read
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
	CapWarning     bool
	Unavailable    bool // metric missing from the baseline or the new snapshot
	Added          bool // function is not in the baseline; only NewValue and the cap figures apply
	Removed        bool // function is in the baseline but not in the new snapshot; one row, no metric
	// RemovalAllowed marks a removal named in --allow-removed; RemovalFailed marks a removal that
	// fails the run because --fail-on-removed is set and the name was not allowed. Only the report
	// uses them; the exit code is decided in run.
	RemovalAllowed bool
	RemovalFailed  bool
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

	return results
}

// addedFunction reports a function that has no baseline: its values and cap usage, never a
// regression, since there is nothing to compare against.
func addedFunction(fn FunctionCost, thresholds Thresholds) []DiffResult {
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
			results = append(results, DiffResult{FunctionName: fn.Name, Metric: v.metric, Added: true, Unavailable: true})
			continue
		}
		capPct, hasCap, capWarning := capUsage(v.metric, *v.value, thresholds)
		results = append(results, DiffResult{
			FunctionName:   fn.Name,
			Metric:         v.metric,
			NewValue:       *v.value,
			AbsoluteCapPct: capPct,
			HasCap:         hasCap,
			CapWarning:     capWarning,
			Added:          true,
		})
	}
	return results
}

func compareOptionalMetric(funcName, metric string, baseVal, newVal *int64, thresholds Thresholds) DiffResult {
	if baseVal == nil || newVal == nil {
		return DiffResult{FunctionName: funcName, Metric: metric, Unavailable: true}
	}
	return compareMetric(funcName, metric, *baseVal, *newVal, thresholds)
}

func compareMetric(funcName, metric string, baseVal, newVal int64, thresholds Thresholds) DiffResult {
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

	regression := false
	if thresholds.MaxDeltaPct > 0 && deltaPct > thresholds.MaxDeltaPct {
		regression = true
	}
	if limit := thresholds.MaxIncrease[metric]; limit > 0 && delta > limit {
		regression = true
	}

	absCapPct, hasCap, capWarning := capUsage(metric, newVal, thresholds)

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
		CapWarning:     capWarning,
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
	return pct, true, thresholds.CapWarningPct > 0 && pct > thresholds.CapWarningPct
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
// or images. Plain names are unchanged.
var cellEscaper = strings.NewReplacer(
	"\\", "\\\\",
	"|", "\\|",
	"`", "\\`",
	"[", "\\[",
	"]", "\\]",
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	"\r\n", " ",
	"\r", " ",
	"\n", " ",
)

// escapeCell returns s escaped for a Markdown table cell (see cellEscaper).
func escapeCell(s string) string {
	return cellEscaper.Replace(s)
}

const (
	statusOK         = "✅ OK"
	diffTableHeader  = "| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |\n"
	diffTableDivider = "|----------|--------|----------|-----|-------|----------|----------|--------|\n"
)

// diffStatus returns the Status cell of a result.
func diffStatus(res DiffResult) string {
	if res.Removed {
		switch {
		case res.RemovalFailed:
			return "❌ REMOVED"
		case res.RemovalAllowed:
			return "🗑️ REMOVED (allowed)"
		}
		return "🗑️ REMOVED"
	}
	if res.Unavailable {
		return "➖ NOT REPORTED"
	}
	if res.Added {
		if res.CapWarning {
			return "🆕 NEW & ⚠️ CAP WARNING"
		}
		return "🆕 NEW"
	}
	if res.Regression && res.CapWarning {
		return "❌ REGRESSION & ⚠️ CAP WARNING"
	}
	if res.Regression {
		return "❌ REGRESSION"
	}
	if res.CapWarning {
		return "⚠️ CAP WARNING"
	}
	return statusOK
}

// writeDiffTable writes the table header and one row per result, in order.
func writeDiffTable(b *strings.Builder, results []DiffResult) {
	b.WriteString(diffTableHeader)
	b.WriteString(diffTableDivider)
	for _, res := range results {
		if res.Removed {
			fmt.Fprintf(b, "| %s | — | n/a | n/a | n/a | n/a | n/a | %s |\n", escapeCell(res.FunctionName), diffStatus(res))
			continue
		}
		if res.Unavailable {
			fmt.Fprintf(b, "| %s | %s | n/a | n/a | n/a | n/a | n/a | %s |\n", escapeCell(res.FunctionName), res.Metric, diffStatus(res))
			continue
		}
		if res.Added {
			fmt.Fprintf(b, "| %s | %s | n/a | %d | n/a | n/a | %s | %s |\n",
				escapeCell(res.FunctionName), res.Metric, res.NewValue, formatCapPct(res), diffStatus(res))
			continue
		}
		fmt.Fprintf(b, "| %s | %s | %d | %d | %d | %s | %s | %s |\n",
			escapeCell(res.FunctionName), res.Metric, res.BaselineValue, res.NewValue, res.Delta, formatChangePct(res), formatCapPct(res), diffStatus(res))
	}
}

// summarizeDiffs counts functions (not rows) by their highest-priority status: regressed, cap
// warning, new, removed, not reported, unchanged. Only non-zero categories are listed.
func summarizeDiffs(results []DiffResult) string {
	type flags struct{ regressed, capWarning, added, removed, notReported bool }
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
		case r.Added:
			f.added = true
		case r.Regression:
			f.regressed = true
		case r.CapWarning:
			f.capWarning = true
		case r.Unavailable:
			f.notReported = true
		}
	}
	var regressed, capWarnings, added, removed, notReported, unchanged int
	for _, name := range order {
		f := byFunction[name]
		switch {
		case f.regressed:
			regressed++
		case f.capWarning:
			capWarnings++
		case f.added:
			added++
		case f.removed:
			removed++
		case f.notReported:
			notReported++
		default:
			unchanged++
		}
	}
	total := len(order)
	var parts []string
	if regressed > 0 {
		parts = append(parts, fmt.Sprintf("%d regressed", regressed))
	}
	if capWarnings > 0 {
		label := "cap warnings"
		if capWarnings == 1 {
			label = "cap warning"
		}
		parts = append(parts, fmt.Sprintf("%d %s", capWarnings, label))
	}
	if added > 0 {
		parts = append(parts, fmt.Sprintf("%d new", added))
	}
	if removed > 0 {
		parts = append(parts, fmt.Sprintf("%d removed", removed))
	}
	if notReported > 0 {
		parts = append(parts, fmt.Sprintf("%d not reported", notReported))
	}
	if unchanged > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", unchanged))
	}
	attention := total - unchanged
	if attention == 0 {
		parts = append([]string{"No changes"}, parts...)
	}
	functions := "functions"
	if total == 1 {
		functions = "function"
	}
	return fmt.Sprintf("**%s** (%d %s)", strings.Join(parts, " · "), total, functions)
}

// FormatDiffs renders the report with a summary line, attention rows in the main table and
// unchanged rows folded into a <details> block.
func FormatDiffs(results []DiffResult) string {
	return formatDiffs(results, false)
}

// FormatDiffsFull renders the same summary and values as FormatDiffs, with every row in one
// table, for places that do not render <details>.
func FormatDiffsFull(results []DiffResult) string {
	return formatDiffs(results, true)
}

func formatDiffs(results []DiffResult, full bool) string {
	// A strings.Builder appends in place; adding to a string in a loop copied the whole report for
	// every row, which is quadratic in the number of functions.
	var markdown strings.Builder
	markdown.WriteString(summarizeDiffs(results))
	markdown.WriteString("\n\n")
	if full {
		writeDiffTable(&markdown, results)
		return markdown.String()
	}

	var attention, unchanged []DiffResult
	for _, r := range results {
		if diffStatus(r) == statusOK {
			unchanged = append(unchanged, r)
		} else {
			attention = append(attention, r)
		}
	}
	if len(attention) > 0 {
		writeDiffTable(&markdown, attention)
	}
	if len(unchanged) > 0 {
		if len(attention) > 0 {
			markdown.WriteString("\n")
		}
		rows := "rows"
		if len(unchanged) == 1 {
			rows = "row"
		}
		fmt.Fprintf(&markdown, "<details>\n<summary>Unchanged (%d %s)</summary>\n\n", len(unchanged), rows)
		writeDiffTable(&markdown, unchanged)
		markdown.WriteString("\n</details>\n")
	}
	return markdown.String()
}
