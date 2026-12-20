package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- #109 improved status ---

func TestCompareMetric_Improved(t *testing.T) {
	tests := []struct {
		name         string
		base, new    int64
		thresholds   Thresholds
		wantImproved bool
	}{
		{"fall at the percentage boundary counts", 1000, 950, Thresholds{ImprovementPct: 5}, true},
		{"fall below the percentage boundary does not count", 1000, 951, Thresholds{ImprovementPct: 5}, false},
		{"fall above the percentage counts", 1000, 900, Thresholds{ImprovementPct: 5}, true},
		{"percentage 0 turns the percentage check off", 1000, 100, Thresholds{ImprovementPct: 0}, false},
		{"fall to zero counts", 50, 0, Thresholds{ImprovementPct: 5}, true},
		{"zero stays zero", 0, 0, Thresholds{ImprovementPct: 5}, false},
		{"rise is not an improvement", 1000, 1100, Thresholds{ImprovementPct: 5}, false},
		{"absolute decrease at its limit counts", 1000, 950, Thresholds{ImprovementPct: 0, MinDecrease: map[string]int64{"CPUInstructions": 50}}, true},
		{"absolute decrease below its limit does not count", 1000, 951, Thresholds{ImprovementPct: 0, MinDecrease: map[string]int64{"CPUInstructions": 50}}, false},
		{"absolute decrease only applies to its metric", 1000, 950, Thresholds{ImprovementPct: 0, MinDecrease: map[string]int64{"ReadBytes": 50}}, false},
		{"large absolute fall counts when the percentage is not met", 1000, 960, Thresholds{ImprovementPct: 10, MinDecrease: map[string]int64{"CPUInstructions": 40}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := compareMetric("mint", "CPUInstructions", tt.base, tt.new, tt.thresholds)
			assert.Equal(t, tt.wantImproved, res.Improved)
			if tt.wantImproved {
				assert.False(t, res.Regression)
				assert.False(t, res.Warning)
			}
		})
	}
}

func TestFormatDiffs_ImprovedStatuses(t *testing.T) {
	tests := []struct {
		name  string
		res   DiffResult
		ascii bool
		want  string
	}{
		{"improved", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 900, Delta: -100, DeltaPct: -10, HasCap: true, Improved: true}, false, "| 📉 IMPROVED |"},
		{"improved and cap warning still shows both", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 900, Delta: -100, DeltaPct: -10, HasCap: true, AbsoluteCapPct: 90, Improved: true, CapWarning: true}, false, "| 📉 IMPROVED & ⚠️ CAP WARNING |"},
		{"improved ascii", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 900, Delta: -100, DeltaPct: -10, HasCap: true, Improved: true}, true, "| IMPROVED "},
		{"improved and cap warning ascii", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 900, Delta: -100, DeltaPct: -10, HasCap: true, AbsoluteCapPct: 90, Improved: true, CapWarning: true}, true, "| IMPROVED & CAP WARNING "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := FormatDiffsMode([]DiffResult{tt.res}, tt.ascii)
			if tt.ascii {
				// Padded ascii cells contain the status followed by spaces before the next pipe.
				status := strings.TrimSuffix(strings.TrimPrefix(tt.want, "| "), " ")
				assert.Contains(t, out, status)
			} else {
				assert.Contains(t, out, tt.want)
			}
		})
	}
}

func TestImprovedFunctionsIgnoresRemovedAndUnavailable(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "a", Improved: true},
		{FunctionName: "a", Improved: true}, // one function, two metrics
		{FunctionName: "b", Removed: true, Improved: true},
		{FunctionName: "c", Unavailable: true, Improved: true},
		{FunctionName: "d", Added: true, Improved: true},
		{FunctionName: "e"},
	}
	assert.Equal(t, 1, improvedFunctions(results))
}

func TestRun_ImprovedStatusAndBaselineHint(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	snapshot := func(cpu int64) string {
		return `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":` + itoa(cpu) + `,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`
	}
	base := write("base.json", snapshot(1000))
	improved := write("improved.json", snapshot(900))
	boundary := write("boundary.json", snapshot(950))
	small := write("small.json", snapshot(960))

	t.Run("improved shows status, stderr line and hint, and leaves the baseline unchanged", func(t *testing.T) {
		before, err := os.ReadFile(base)
		require.NoError(t, err)
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", improved, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code)
		assert.Contains(t, stdout.String(), "IMPROVED")
		assert.Contains(t, stdout.String(), "Update the baseline to keep the gain")
		assert.Contains(t, stdout.String(), "--baseline "+base)
		assert.Contains(t, stdout.String(), "--output-json "+base)
		assert.Contains(t, stderr.String(), "Improved: 1 function(s).")
		after, err := os.ReadFile(base)
		require.NoError(t, err)
		assert.Equal(t, string(before), string(after), "the hint must not change a file")
	})
	t.Run("boundary value 5% counts by default", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		assert.Equal(t, exitOK, run(context.Background(), []string{"--baseline", base, "--new", boundary, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr))
		assert.Contains(t, stdout.String(), "IMPROVED")
	})
	t.Run("boundary value below the percentage is OK", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		assert.Equal(t, exitOK, run(context.Background(), []string{"--baseline", base, "--new", small, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr))
		assert.NotContains(t, stdout.String(), "IMPROVED")
		assert.NotContains(t, stderr.String(), "Improved:")
	})
	t.Run("improvement-pct 0 turns it off", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		assert.Equal(t, exitOK, run(context.Background(), []string{"--baseline", base, "--new", improved, "--cap-warning-pct", "0", "--improvement-pct", "0"}, strings.NewReader(""), &stdout, &stderr))
		assert.NotContains(t, stdout.String(), "IMPROVED")
	})
	t.Run("absolute decrease flag counts a fall below the percentage", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		assert.Equal(t, exitOK, run(context.Background(), []string{"--baseline", base, "--new", small, "--cap-warning-pct", "0", "--improvement-pct", "0", "--min-cpu-decrease", "40"}, strings.NewReader(""), &stdout, &stderr))
		assert.Contains(t, stdout.String(), "IMPROVED")
		assert.Contains(t, stderr.String(), "Improved: 1 function(s).")
	})
	t.Run("negative improvement thresholds are rejected", func(t *testing.T) {
		for _, flag := range []string{"--improvement-pct", "--min-cpu-decrease"} {
			var stdout, stderr bytes.Buffer
			assert.Equal(t, exitError, run(context.Background(), []string{"--baseline", base, "--new", improved, flag, "-1"}, strings.NewReader(""), &stdout, &stderr))
			assert.Contains(t, stderr.String(), "Thresholds must not be negative.")
		}
	})
}

func itoa(n int64) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(jsonNumber(n), ",", ""), " ", ""))
}

func jsonNumber(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if neg {
		return "-" + string(digits)
	}
	return string(digits)
}

// --- #122 warning level ---

func TestCompareMetric_WarningLevel(t *testing.T) {
	tests := []struct {
		name           string
		base, new      int64
		thresholds     Thresholds
		wantWarning    bool
		wantRegression bool
	}{
		{"rise at the warning limit is not a warning", 1000, 1050, Thresholds{MaxDeltaPct: 10, WarnDeltaPct: 5}, false, false},
		{"rise above the warning limit is a warning", 1000, 1060, Thresholds{MaxDeltaPct: 10, WarnDeltaPct: 5}, true, false},
		{"rise at the regression limit is still only a warning", 1000, 1100, Thresholds{MaxDeltaPct: 10, WarnDeltaPct: 5}, true, false},
		{"rise above the regression limit is a regression, not a warning", 1000, 1110, Thresholds{MaxDeltaPct: 10, WarnDeltaPct: 5}, false, true},
		{"off by default", 1000, 1060, Thresholds{MaxDeltaPct: 10}, false, false},
		{"absolute warning above its limit", 1000, 1060, Thresholds{MaxDeltaPct: 0, WarnIncrease: map[string]int64{"CPUInstructions": 50}}, true, false},
		{"absolute warning at its limit", 1000, 1050, Thresholds{MaxDeltaPct: 0, WarnIncrease: map[string]int64{"CPUInstructions": 50}}, false, false},
		{"absolute warning below the absolute regression limit", 1000, 1060, Thresholds{MaxDeltaPct: 0, MaxIncrease: map[string]int64{"CPUInstructions": 100}, WarnIncrease: map[string]int64{"CPUInstructions": 50}}, true, false},
		{"absolute regression wins over warning", 1000, 1110, Thresholds{MaxDeltaPct: 0, MaxIncrease: map[string]int64{"CPUInstructions": 100}, WarnIncrease: map[string]int64{"CPUInstructions": 50}}, false, true},
		{"fall is not a warning", 1000, 900, Thresholds{MaxDeltaPct: 10, WarnDeltaPct: 5}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := compareMetric("mint", "CPUInstructions", tt.base, tt.new, tt.thresholds)
			assert.Equal(t, tt.wantWarning, res.Warning)
			assert.Equal(t, tt.wantRegression, res.Regression)
		})
	}
}

func TestFormatDiffs_WarningStatuses(t *testing.T) {
	tests := []struct {
		name string
		res  DiffResult
		want string
	}{
		{"warning", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1060, Delta: 60, DeltaPct: 6, HasCap: true, Warning: true}, "| ⚠️ WARNING |"},
		{"warning and cap warning", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1060, Delta: 60, DeltaPct: 6, HasCap: true, AbsoluteCapPct: 90, Warning: true, CapWarning: true}, "| ⚠️ WARNING & ⚠️ CAP WARNING |"},
		{"regression and cap warning unchanged", DiffResult{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 50, NewValue: 90, Delta: 40, DeltaPct: 80, HasCap: true, Regression: true, CapWarning: true}, "| ❌ REGRESSION & ⚠️ CAP WARNING |"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, FormatDiffs([]DiffResult{tt.res}), tt.want)
		})
	}
}

func TestRun_WarningLevel(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	snapshot := func(cpu int64) string {
		return `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":` + itoa(cpu) + `,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`
	}
	base := write("base.json", snapshot(1000))
	warning := write("warning.json", snapshot(1060))
	regression := write("regression.json", snapshot(1120))

	t.Run("warning does not fail by default and reports its count on stderr", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", warning, "--cap-warning-pct", "0", "--warn-delta-pct", "5"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code)
		assert.Contains(t, stdout.String(), "⚠️ WARNING")
		assert.Contains(t, stderr.String(), "Warning: 1 metric(s) rose above the warning limit.")
	})
	t.Run("report is unchanged when the warning level is off", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", warning, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code)
		assert.NotContains(t, stdout.String(), "WARNING")
		assert.NotContains(t, stderr.String(), "warning limit")
	})
	t.Run("--fail-on-warning makes a warning exit 1", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", warning, "--cap-warning-pct", "0", "--warn-delta-pct", "5", "--fail-on-warning"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stderr.String(), "--fail-on-warning is set")
	})
	t.Run("regression still exits 1 without --fail-on-warning", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", regression, "--cap-warning-pct", "0", "--warn-delta-pct", "5"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stdout.String(), "❌ REGRESSION")
		assert.NotContains(t, stdout.String(), "WARNING")
	})
	t.Run("warning above the regression limit exits 2", func(t *testing.T) {
		for _, args := range [][]string{
			{"--warn-delta-pct", "10", "--max-delta-pct", "10"},
			{"--warn-delta-pct", "11", "--max-delta-pct", "10"},
			{"--warn-cpu-increase", "200", "--max-cpu-increase", "100"},
		} {
			var stdout, stderr bytes.Buffer
			full := append([]string{"--baseline", base, "--new", warning, "--cap-warning-pct", "0"}, args...)
			assert.Equal(t, exitError, run(context.Background(), full, strings.NewReader(""), &stdout, &stderr))
			assert.Contains(t, stderr.String(), "a warning can never show")
		}
	})
	t.Run("negative warning thresholds are rejected", func(t *testing.T) {
		for _, flag := range []string{"--warn-delta-pct", "--warn-cpu-increase"} {
			var stdout, stderr bytes.Buffer
			assert.Equal(t, exitError, run(context.Background(), []string{"--baseline", base, "--new", warning, flag, "-1"}, strings.NewReader(""), &stdout, &stderr))
			assert.Contains(t, stderr.String(), "Thresholds must not be negative.")
		}
	})
}

// TestWarningTableMatchesReadme checks the combination table in README.md against the formatter
// and the exit rule. Each row lists the rise case, cap warning, status, and the exit code without
// and with --fail-on-warning.
func TestWarningTableMatchesReadme(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	require.NoError(t, err)
	start := strings.Index(string(readme), "<!-- warn-table-start -->")
	end := strings.Index(string(readme), "<!-- warn-table-end -->")
	require.True(t, start >= 0 && end > start, "README.md needs the warning table markers")

	cases := []struct {
		name        string
		res         DiffResult
		wantStatus  string
		wantDefault int
		wantFail    int
	}{
		{"ok", DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1000, HasCap: true}, "✅ OK", 0, 0},
		{"warning", DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1060, Delta: 60, DeltaPct: 6, HasCap: true, Warning: true}, "⚠️ WARNING", 0, 1},
		{"regression", DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1120, Delta: 120, DeltaPct: 12, HasCap: true, Regression: true}, "❌ REGRESSION", 1, 1},
		{"warning and cap", DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1060, Delta: 60, DeltaPct: 6, HasCap: true, AbsoluteCapPct: 90, Warning: true, CapWarning: true}, "⚠️ WARNING & ⚠️ CAP WARNING", 0, 1},
		{"regression and cap", DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1120, Delta: 120, DeltaPct: 12, HasCap: true, AbsoluteCapPct: 90, Regression: true, CapWarning: true}, "❌ REGRESSION & ⚠️ CAP WARNING", 1, 1},
		{"cap only", DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1000, NewValue: 1000, HasCap: true, AbsoluteCapPct: 90, CapWarning: true}, "⚠️ CAP WARNING", 0, 0},
	}
	table := string(readme)[start:end]
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.wantStatus, statusCell(c.res))
			// The exit rule the CLI applies for a warning row.
			gotDefault := 0
			if c.res.Regression {
				gotDefault = 1
			}
			gotFail := gotDefault
			if c.res.Warning {
				gotFail = 1
			}
			assert.Equal(t, c.wantDefault, gotDefault)
			assert.Equal(t, c.wantFail, gotFail)
			row := "| " + c.name + " | " + c.wantStatus + " | `" + itoa(int64(c.wantDefault)) + "` | `" + itoa(int64(c.wantFail)) + "` |"
			assert.Contains(t, table, row)
		})
	}
}

// statusCell returns the Status cell of a one-row default report.
func statusCell(res DiffResult) string {
	markdown := FormatDiffsFull([]DiffResult{res})
	lines := strings.Split(strings.TrimSpace(markdown), "\n")
	last := lines[len(lines)-1]
	parts := strings.Split(last, "|")
	return strings.TrimSpace(parts[len(parts)-2])
}

// --- #113 ascii mode ---

func TestFormatDiffsMode_ASCII(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "ok_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 10, HasCap: true},
		{FunctionName: "regressed_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 20, Delta: 10, DeltaPct: 100, HasCap: true, Regression: true},
		{FunctionName: "cap_fn", Metric: "CPUInstructions", BaselineValue: 90, NewValue: 90, AbsoluteCapPct: 90, HasCap: true, CapWarning: true},
		{FunctionName: "regressed_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 20, Delta: 10, DeltaPct: 100, HasCap: true, Regression: true, CapWarning: true},
		{FunctionName: "warned_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 11, Delta: 1, DeltaPct: 10, HasCap: true, Warning: true},
		{FunctionName: "warned_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 11, Delta: 1, DeltaPct: 10, HasCap: true, Warning: true, CapWarning: true},
		{FunctionName: "improved_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 5, Delta: -5, DeltaPct: -50, HasCap: true, Improved: true},
		{FunctionName: "improved_fn", Metric: "CPUInstructions", BaselineValue: 10, NewValue: 5, Delta: -5, DeltaPct: -50, HasCap: true, Improved: true, CapWarning: true},
		{FunctionName: "new_fn", Metric: "CPUInstructions", NewValue: 10, HasCap: true, Added: true},
		{FunctionName: "new_fn", Metric: "CPUInstructions", NewValue: 10, HasCap: true, Added: true, CapWarning: true},
		{FunctionName: "gone_fn", Removed: true},
		{FunctionName: "old_fn", Metric: "ReadEntries", Unavailable: true},
	}
	out := FormatDiffsMode(results, true)
	for i := 0; i < len(out); i++ {
		assert.Less(t, out[i], byte(128), "byte %d at offset %d is not ASCII", out[i], i)
	}
	for _, want := range []string{"OK", "REGRESSION", "WARNING", "CAP WARNING", "IMPROVED", "NEW", "REMOVED", "NOT REPORTED", "| - "} {
		assert.Contains(t, out, want)
	}
	for _, no := range []string{"✅", "❌", "⚠️", "📉", "🆕", "🗑️", "➖", "—"} {
		assert.NotContains(t, out, no)
	}
	// Default output is unchanged and still uses the emoji statuses.
	assert.Equal(t, FormatDiffs(results), FormatDiffsMode(results, false))
	assert.Contains(t, FormatDiffs(results), "❌ REGRESSION")
}

func TestFormatDiffsMode_ASCIIColumnsLineUp(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1, HasCap: true},
		{FunctionName: "a_very_long_function_name_for_alignment", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 2, Delta: 1, DeltaPct: 100, HasCap: true, Regression: true},
	}
	out := FormatDiffsMode(results, true)
	// Only the table lines are padded; the summary line above the table is not.
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(line, "|") {
			lines = append(lines, line)
		}
	}
	require.NotEmpty(t, lines)
	width := len([]rune(lines[0]))
	for _, line := range lines {
		assert.Equal(t, width, len([]rune(line)), "line is not padded to the same width: %q", line)
	}
}

func TestFormatDiffsMode_ASCIINonASCIIFunctionName(t *testing.T) {
	out := FormatDiffsMode([]DiffResult{{FunctionName: "café😀", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1, HasCap: true}}, true)
	for i := 0; i < len(out); i++ {
		assert.Less(t, out[i], byte(128))
	}
	assert.Contains(t, out, `caf\u00e9\U0001f600`)
	// Two different non-ASCII names stay distinguishable.
	other := FormatDiffsMode([]DiffResult{{FunctionName: "cafè", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1, HasCap: true}}, true)
	assert.NotEqual(t, out, other)
}

func TestFormatExecutionsMode_ASCII(t *testing.T) {
	results := []ExecResult{
		{Name: "ran_fn", Ran: true, Status: "SUCCESS", TxHash: "abcdef0123456789"},
		{Name: "failed_fn", Failure: "Trapped: café", TxHash: "abcdef0123456789"},
		{Name: "skipped_fn", NotRun: "needs a signature"},
	}
	out := FormatExecutionsMode("testnet", "", results, true)
	for i := 0; i < len(out); i++ {
		assert.Less(t, out[i], byte(128), "byte %d at offset %d is not ASCII", out[i], i)
	}
	assert.Contains(t, out, "RAN: SUCCESS")
	assert.Contains(t, out, "FAILED: Trapped: caf\\u00e9")
	assert.Contains(t, out, "NOT RUN: needs a signature")
	assert.Equal(t, FormatExecutions("testnet", "", results), FormatExecutionsMode("testnet", "", results, false))
}

func TestRun_ASCIIFlagAndEnv(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	snapshot := `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`
	base := write("base.json", snapshot)
	improved := write("improved.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":900,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`)

	runASCII := func(t *testing.T, env string, args ...string) (int, string, string) {
		if env == "" {
			t.Setenv(asciiEnv, "")
		} else {
			t.Setenv(asciiEnv, env)
		}
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append([]string{"--baseline", base, "--new", improved, "--cap-warning-pct", "0"}, args...), strings.NewReader(""), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	t.Run("flag turns it on and stdout and stderr stay ASCII", func(t *testing.T) {
		code, stdout, stderr := runASCII(t, "", "--ascii")
		assert.Equal(t, exitOK, code)
		for _, out := range []string{stdout, stderr} {
			for i := 0; i < len(out); i++ {
				assert.Less(t, out[i], byte(128), "non-ASCII byte in output: %q", out)
			}
		}
		assert.Contains(t, stdout, "IMPROVED")
		assert.Contains(t, stderr, "Improved: 1 function(s).")
	})
	t.Run("environment variable turns it on", func(t *testing.T) {
		code, stdout, stderr := runASCII(t, "1")
		assert.Equal(t, exitOK, code)
		assert.Contains(t, stdout, "IMPROVED")
		for i := 0; i < len(stdout); i++ {
			assert.Less(t, stdout[i], byte(128))
		}
		for i := 0; i < len(stderr); i++ {
			assert.Less(t, stderr[i], byte(128))
		}
	})
	t.Run("flag wins over environment variable", func(t *testing.T) {
		code, stdout, _ := runASCII(t, "1", "--ascii=false")
		assert.Equal(t, exitOK, code)
		assert.Contains(t, stdout, "📉 IMPROVED")
	})
}

func TestASCIIWriter(t *testing.T) {
	var b bytes.Buffer
	w := asciiWriter{&b}
	n, err := w.Write([]byte("ok café 😀"))
	require.NoError(t, err)
	assert.Equal(t, len([]byte("ok café 😀")), n)
	assert.Equal(t, `ok caf\u00e9 \U0001f600`, b.String())
}
