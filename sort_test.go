package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func functionOrder(output string) []string {
	var order []string
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| Function") {
			continue
		}
		name := strings.TrimSpace(strings.SplitN(strings.TrimPrefix(line, "| "), " |", 2)[0])
		if name != "" && !seen[name] {
			seen[name] = true
			order = append(order, name)
		}
	}
	return order
}

func TestSortResults_Severity(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "ok", Metric: "CPUInstructions"},
		{FunctionName: "warn", Metric: "CPUInstructions", CapWarning: true},
		{FunctionName: "reg", Metric: "CPUInstructions", Regression: true},
		{FunctionName: "added", Metric: "CPUInstructions", Added: true},
		{FunctionName: "removed", Metric: "CPUInstructions", Removed: true},
		{FunctionName: "missing", Metric: "CPUInstructions", Unavailable: true},
		{FunctionName: "added-warn", Metric: "CPUInstructions", Added: true, CapWarning: true},
		{FunctionName: "reg2", Metric: "CPUInstructions", Regression: true},
	}
	got := functionOrder(FormatDiffsFull(sortResults(results, sortSeverity)))
	assert.Equal(t, []string{"reg", "reg2", "warn", "added-warn", "added", "removed", "missing", "ok"}, got)
}

func TestSortResults_Change(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "ok", Metric: "CPUInstructions", DeltaPct: 0},
		{FunctionName: "down", Metric: "CPUInstructions", DeltaPct: -25},
		{FunctionName: "up", Metric: "CPUInstructions", DeltaPct: 50},
		{FunctionName: "fromzero", Metric: "CPUInstructions", DeltaPct: 100, RiseFromZero: true},
		{FunctionName: "big", Metric: "CPUInstructions", DeltaPct: 300},
		{FunctionName: "added", Metric: "CPUInstructions", Added: true},
		{FunctionName: "removed", Metric: "CPUInstructions", Removed: true},
		{FunctionName: "missing", Metric: "CPUInstructions", Unavailable: true},
	}
	got := functionOrder(FormatDiffsFull(sortResults(results, sortChange)))
	assert.Equal(t, []string{"fromzero", "big", "up", "ok", "down", "added", "removed", "missing"}, got)
}

// Sorting never adds, drops or changes a row, and keeps each function's rows together.
func TestSortResults_KeepsEveryRow(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "a", Metric: "CPUInstructions", Regression: true, DeltaPct: 20},
		{FunctionName: "a", Metric: "ReadBytes", DeltaPct: 5},
		{FunctionName: "b", Metric: "CPUInstructions", CapWarning: true, DeltaPct: 0},
		{FunctionName: "b", Metric: "WriteBytes", DeltaPct: 0},
		{FunctionName: "c", Metric: "CPUInstructions", Added: true},
		{FunctionName: "d", Metric: "CPUInstructions", Removed: true},
	}
	for _, order := range []string{sortFixture, sortSeverity, sortChange} {
		t.Run(order, func(t *testing.T) {
			got := sortResults(results, order)
			assert.ElementsMatch(t, results, got, "no row added, dropped or changed")
			seen := map[string]bool{}
			var last string
			for _, r := range got {
				if r.FunctionName != last {
					assert.False(t, seen[r.FunctionName], "rows of %s must stay together", r.FunctionName)
					seen[r.FunctionName] = true
					last = r.FunctionName
				}
			}
		})
	}
	assert.Equal(t, results, sortResults(results, sortFixture), "fixture order is unchanged")
}

func TestLimitResults(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "a", Metric: "CPUInstructions"},
		{FunctionName: "a", Metric: "ReadBytes"},
		{FunctionName: "b", Metric: "CPUInstructions"},
		{FunctionName: "c", Metric: "CPUInstructions"},
	}
	kept, total, omitted := limitResults(results, 2)
	assert.Equal(t, 3, total)
	assert.Equal(t, 1, omitted)
	assert.Equal(t, results[:3], kept)

	all, total, omitted := limitResults(results, 0)
	assert.Equal(t, 3, total)
	assert.Equal(t, 0, omitted)
	assert.Equal(t, results, all)

	all, total, omitted = limitResults(results, 10)
	assert.Equal(t, 3, total)
	assert.Equal(t, 0, omitted)
	assert.Equal(t, results, all)
}

func TestOrderExecResults(t *testing.T) {
	ordered := []DiffResult{
		{FunctionName: "c", Metric: "CPUInstructions"},
		{FunctionName: "a", Metric: "CPUInstructions"},
	}
	exec := []ExecResult{{Name: "a", Ran: true}, {Name: "b", Ran: true}, {Name: "c", Ran: true}}
	got := orderExecResults(exec, ordered)
	require.Len(t, got, 2, "functions left out by --top are left out")
	assert.Equal(t, []string{"c", "a"}, []string{got[0].Name, got[1].Name})
}

// Sort orders, --top and the hidden regression outside --top through run().
func TestRunSortAndTop(t *testing.T) {
	dir := t.TempDir()
	severityBase := writeFile(t, dir, "severity-base.json", `{"schema_version": "2.0", "functions": [
		{"name": "ok", "cpu_instructions": 1000},
		{"name": "warn", "cpu_instructions": 350000000},
		{"name": "reg", "cpu_instructions": 1000},
		{"name": "fromzero", "cpu_instructions": 0},
		{"name": "removed", "cpu_instructions": 1000}
	]}`)
	severityNew := writeFile(t, dir, "severity-new.json", `{"schema_version": "2.0", "functions": [
		{"name": "ok", "cpu_instructions": 1000},
		{"name": "warn", "cpu_instructions": 350000000},
		{"name": "reg", "cpu_instructions": 2000},
		{"name": "fromzero", "cpu_instructions": 500},
		{"name": "added", "cpu_instructions": 1000}
	]}`)
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	t.Run("severity", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", severityBase, "--new", severityNew, "--rpc-url", rpc.URL, "--sort", "severity"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code, stderr.String())
		assert.Equal(t, []string{"reg", "fromzero", "warn", "added", "removed", "ok"}, functionOrder(stdout.String()))
	})

	t.Run("severity with top", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", severityBase, "--new", severityNew, "--rpc-url", rpc.URL, "--sort", "severity", "--top", "2"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code, stderr.String())
		assert.Equal(t, []string{"reg", "fromzero"}, functionOrder(stdout.String()))
		assert.Contains(t, stdout.String(), "Showing the first 2 of 6 functions (4 left out by --top)")
		assert.NotContains(t, stdout.String(), "| ok |")
	})

	changeBase := writeFile(t, dir, "change-base.json", `{"schema_version": "2.0", "functions": [
		{"name": "ok", "cpu_instructions": 100},
		{"name": "down", "cpu_instructions": 100},
		{"name": "up", "cpu_instructions": 100},
		{"name": "fromzero", "cpu_instructions": 0},
		{"name": "big", "cpu_instructions": 100}
	]}`)
	changeNew := writeFile(t, dir, "change-new.json", `{"schema_version": "2.0", "functions": [
		{"name": "ok", "cpu_instructions": 100},
		{"name": "down", "cpu_instructions": 90},
		{"name": "up", "cpu_instructions": 150},
		{"name": "fromzero", "cpu_instructions": 5},
		{"name": "big", "cpu_instructions": 400},
		{"name": "added", "cpu_instructions": 100}
	]}`)
	t.Run("change", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", changeBase, "--new", changeNew, "--cap-warning-pct", "0", "--max-delta-pct", "0", "--sort", "change"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code, stderr.String())
		assert.Equal(t, []string{"fromzero", "big", "up", "ok", "down", "added"}, functionOrder(stdout.String()))
	})

	t.Run("exit code uses every function even when --top hides a regression", func(t *testing.T) {
		topBase := writeFile(t, dir, "top-base.json", `{"schema_version": "2.0", "functions": [
			{"name": "a", "cpu_instructions": 100},
			{"name": "b", "cpu_instructions": 100}
		]}`)
		topNew := writeFile(t, dir, "top-new.json", `{"schema_version": "2.0", "functions": [
			{"name": "a", "cpu_instructions": 100},
			{"name": "b", "cpu_instructions": 200}
		]}`)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", topBase, "--new", topNew, "--cap-warning-pct", "0", "--top", "1"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code, stderr.String())
		assert.Equal(t, []string{"a"}, functionOrder(stdout.String()))
		assert.Contains(t, stdout.String(), "Showing the first 1 of 2 functions (1 left out by --top)")
	})
}
