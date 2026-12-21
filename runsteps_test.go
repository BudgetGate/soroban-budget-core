package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseArgs(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(config, []byte(`{"max-delta-pct": 25, "sort": "change"}`), 0o644))
	tests := []struct {
		name       string
		args       []string
		wantDone   bool
		wantCode   int
		wantStdout string
		wantStderr string
		wantDelta  float64
		wantSort   string
	}{
		{name: "defaults", args: []string{"--new", "x.json"}, wantDelta: 10, wantSort: "fixture"},
		{name: "help", args: []string{"-h"}, wantDone: true, wantCode: exitOK, wantStdout: "Usage: budget-core"},
		{name: "unknown flag", args: []string{"--nosuch"}, wantDone: true, wantCode: exitError, wantStderr: "Unknown option --nosuch."},
		{name: "config file fills what was not given", args: []string{"--config", config, "--new", "x.json"}, wantDelta: 25, wantSort: "change"},
		{name: "the command line wins over the config file", args: []string{"--config", config, "--max-delta-pct", "5", "--new", "x.json"}, wantDelta: 5, wantSort: "change"},
		{name: "missing config file", args: []string{"--config", filepath.Join(dir, "missing.json")}, wantDone: true, wantCode: exitError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			_, o, code, done := parseArgs(tt.args, &stdout, &stderr)
			assert.Equal(t, tt.wantDone, done, "stderr: %s", stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if done {
				assert.Equal(t, tt.wantCode, code)
				return
			}
			assert.Equal(t, tt.wantDelta, *o.maxDeltaPct)
			assert.Equal(t, tt.wantSort, *o.sortOrder)
		})
	}
}

// validateParsed prepares the options as run does before validating them: the fixture list and
// the default RPC URL.
func validateParsed(fs *flag.FlagSet, o *options) (Thresholds, []string) {
	fixtureArgs := *o.fixtures
	*o.fixture = strings.Join(fixtureArgs, ", ")
	if *o.rpcURL == "" {
		*o.rpcURL = defaultRPCURL
	}
	return validateOptions(fs, o, fixtureArgs)
}

func TestValidateOptions(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "valid", args: []string{"--new", "x.json"}},
		{name: "nothing to compare", args: nil, want: []string{"Must provide either --new or --fixture."}},
		{name: "NaN threshold", args: []string{"--new", "x.json", "--max-delta-pct", "NaN"}, want: []string{"Thresholds must be finite numbers (use 0 to disable a check)."}},
		{name: "every problem, in order", args: []string{"--new", "x.json", "--fixture", "f.json", "--max-cpu-increase", "-1", "--top", "-2", "--rpc-url", "ftp://x"}, want: []string{
			"Thresholds must not be negative.",
			"--top must not be negative.",
			"Provide only one of --new or --fixture.",
			"--rpc-url must be an absolute http(s) URL.",
		}},
		{name: "warning limit at the regression limit", args: []string{"--new", "x.json", "--warn-delta-pct", "10"}, want: []string{"--warn-delta-pct must be below --max-delta-pct; at or above it a warning can never show."}},
		{name: "show-caps works alone", args: []string{"--show-caps", "--new", "x.json"}, want: []string{"--show-caps works alone; do not combine it with --baseline, --new or --fixture."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			fs, o, _, done := parseArgs(tt.args, &stdout, &stderr)
			require.False(t, done, stderr.String())
			_, problems := validateParsed(fs, o)
			assert.Equal(t, tt.want, problems)
		})
	}

	t.Run("thresholds come from the flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		fs, o, _, _ := parseArgs([]string{"--new", "x.json", "--max-delta-pct", "7", "--warn-delta-pct", "3", "--max-cpu-increase", "500", "--ceiling-write-entries", "9", "--cap-warning-pct", "90"}, &stdout, &stderr)
		thresholds, problems := validateParsed(fs, o)
		require.Empty(t, problems)
		assert.Equal(t, 7.0, thresholds.MaxDeltaPct)
		assert.Equal(t, 3.0, thresholds.WarnDeltaPct)
		assert.Equal(t, 90.0, thresholds.CapWarningPct)
		assert.Equal(t, int64(500), thresholds.MaxIncrease["CPUInstructions"])
		assert.Equal(t, int64(9), thresholds.Ceilings["WriteEntries"])
	})
}

func TestExitDecision(t *testing.T) {
	regression := DiffResult{FunctionName: "f", Metric: "CPUInstructions", BaselineValue: 100, NewValue: 200, Delta: 100, DeltaPct: 100, Regression: true, BrokenPct: true, PctLimit: 10}
	removed := DiffResult{FunctionName: "g", Removed: true, RemovalFailed: true}
	capped := DiffResult{FunctionName: "h", Metric: "WriteBytes", NewValue: 120, CapLimit: 132, AbsoluteCapPct: 90.9, CapWarning: true}
	tests := []struct {
		name       string
		v          verdict
		want       int
		wantStderr []string
	}{
		{name: "nothing wrong", v: verdict{}, want: exitOK},
		{name: "a failed execution", v: verdict{execFailed: true, execResults: []ExecResult{{Name: "f", Failure: "txFailed"}}}, want: exitRegression,
			wantStderr: []string{"Failing: a fixture call failed when executed.", "  - f: txFailed"}},
		{name: "a regression", v: verdict{results: []DiffResult{regression}}, want: exitRegression,
			wantStderr: []string{"Failing: a cost limit was broken.", "  - f CPUInstructions: +100.00% > 10% (--max-delta-pct)"}},
		{name: "a removal and a regression print both, removal first", v: verdict{results: []DiffResult{regression, removed}}, want: exitRegression,
			wantStderr: []string{`Failing: functions removed: "g" and --fail-on-removed is set.`, "Failing: a cost limit was broken."}},
		{name: "a removal alone", v: verdict{results: []DiffResult{removed}}, want: exitRegression},
		{name: "a cap warning does not fail by default", v: verdict{results: []DiffResult{capped}}, want: exitOK},
		{name: "a cap warning with --fail-on-cap-warning", v: verdict{results: []DiffResult{capped}, failOnCapWarning: true, capWarningPct: 80}, want: exitRegression,
			wantStderr: []string{"Failing: 1 cap warning(s) and --fail-on-cap-warning is set.", "(--cap-warning-pct 80%)"}},
		{name: "a stale baseline with --fail-on-stale-baseline", v: verdict{staleFuncs: []string{"f"}, failOnStaleBaseline: true, staleBaselinePct: 20}, want: exitRegression,
			wantStderr: []string{`Failing: the baseline is more than 20% above this run for "f"`}},
		{name: "warnings do not fail by default", v: verdict{warnCount: 2}, want: exitOK},
		{name: "warnings with --fail-on-warning", v: verdict{warnCount: 2, failOnWarning: true}, want: exitRegression,
			wantStderr: []string{"Failing: 2 warning(s) and --fail-on-warning is set."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			assert.Equal(t, tt.want, exitDecision(&stderr, tt.v))
			if len(tt.wantStderr) == 0 && tt.want == exitOK {
				assert.Empty(t, stderr.String())
			}
			last := -1
			for _, line := range tt.wantStderr {
				i := strings.Index(stderr.String(), line)
				require.GreaterOrEqual(t, i, 0, "missing %q in %q", line, stderr.String())
				assert.Greater(t, i, last, "%q out of order", line)
				last = i
			}
		})
	}
}
