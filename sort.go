package main

import (
	"slices"
	"strings"
)

// Sort orders accepted by --sort. The default keeps fixture order.
const (
	sortFixture  = "fixture"
	sortSeverity = "severity"
	sortChange   = "change"
)

// functionGroup is all rows of one function, in their original order.
type functionGroup struct {
	name  string
	rows  []DiffResult
	index int // first position in the input, so ties stay in fixture order
}

func functionGroups(results []DiffResult) []functionGroup {
	var groups []functionGroup
	byName := map[string]int{}
	for _, r := range results {
		i, ok := byName[r.FunctionName]
		if !ok {
			byName[r.FunctionName] = len(groups)
			groups = append(groups, functionGroup{name: r.FunctionName, index: len(groups)})
			i = len(groups) - 1
		}
		groups[i].rows = append(groups[i].rows, r)
	}
	return groups
}

// rowSeverity ranks one row: lower is more urgent. A row that is both new and a cap warning
// counts by its cap warning; a row that is both a regression and a cap warning counts by its
// regression.
func rowSeverity(r DiffResult) int {
	switch {
	case r.Regression:
		return 0
	case r.CapWarning:
		return 1
	case r.Added:
		return 2
	case r.Removed:
		return 3
	case r.Unavailable:
		return 4
	default:
		return 5
	}
}

func groupSeverity(g functionGroup) int {
	worst := 5
	for _, r := range g.rows {
		worst = min(worst, rowSeverity(r))
	}
	return worst
}

// changeKey is the worst change of one function: a rise from zero first, then measured
// percentage changes from largest rise to largest drop. Functions with no measured change (new,
// removed, not reported) sort after the measured ones.
type changeKey struct {
	riseFromZero bool
	hasChange    bool
	pct          float64
}

func groupChange(g functionGroup) changeKey {
	var key changeKey
	for _, r := range g.rows {
		if r.Added || r.Removed || r.Unavailable {
			continue
		}
		if r.RiseFromZero {
			key.riseFromZero = true
			key.hasChange = true
			continue
		}
		if !key.hasChange || r.DeltaPct > key.pct {
			key.hasChange = true
			key.pct = r.DeltaPct
		}
	}
	return key
}

// sortResults reorders rows for --sort, keeping every row of one function together. The input
// rows are not changed; sorting never adds, drops or edits a row. Ties keep fixture order.
func sortResults(results []DiffResult, order string) []DiffResult {
	if order == "" {
		order = sortFixture
	}
	if order == sortFixture {
		return slices.Clone(results)
	}
	groups := functionGroups(results)
	switch order {
	case sortSeverity:
		slices.SortStableFunc(groups, func(a, b functionGroup) int {
			return groupSeverity(a) - groupSeverity(b)
		})
	case sortChange:
		slices.SortStableFunc(groups, func(a, b functionGroup) int {
			ka, kb := groupChange(a), groupChange(b)
			switch {
			case ka.riseFromZero != kb.riseFromZero:
				if ka.riseFromZero {
					return -1
				}
				return 1
			case ka.hasChange != kb.hasChange:
				if ka.hasChange {
					return -1
				}
				return 1
			case ka.hasChange && ka.pct != kb.pct:
				if ka.pct > kb.pct {
					return -1
				}
				return 1
			}
			return 0
		})
	}
	out := make([]DiffResult, 0, len(results))
	for _, g := range groups {
		out = append(out, g.rows...)
	}
	return out
}

// limitResults keeps the rows of the first top functions. top <= 0 keeps every function. It
// returns the kept rows, the total number of functions and how many were left out.
func limitResults(results []DiffResult, top int) (kept []DiffResult, total, omitted int) {
	groups := functionGroups(results)
	total = len(groups)
	if top <= 0 || top >= total {
		return results, total, 0
	}
	kept = make([]DiffResult, 0, len(results))
	for _, g := range groups[:top] {
		kept = append(kept, g.rows...)
	}
	return kept, total, total - top
}

// orderExecResults orders execution results to match the report's function order and drops any
// function left out by --top. A name missing from ordered (which should not happen) stays at the
// end in its original order.
func orderExecResults(results []ExecResult, ordered []DiffResult) []ExecResult {
	rank := map[string]int{}
	for i, r := range ordered {
		if _, ok := rank[r.FunctionName]; !ok {
			rank[r.FunctionName] = i
		}
	}
	kept := make([]ExecResult, 0, len(results))
	for _, r := range results {
		if _, ok := rank[r.Name]; ok {
			kept = append(kept, r)
		}
	}
	slices.SortStableFunc(kept, func(a, b ExecResult) int {
		ra, rb := rank[a.Name], rank[b.Name]
		if ra < rb {
			return -1
		}
		if ra > rb {
			return 1
		}
		return 0
	})
	return kept
}

// validSortOrder reports whether order is one of the accepted --sort values.
func validSortOrder(order string) bool {
	switch strings.TrimSpace(order) {
	case sortFixture, sortSeverity, sortChange:
		return true
	}
	return false
}
