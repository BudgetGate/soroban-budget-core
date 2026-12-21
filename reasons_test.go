package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegressionReasons(t *testing.T) {
	base := FunctionCost{Name: "f", CPUInstructions: 1000, ReadBytes: 0, WriteBytes: 0, ReadEntries: int64Ptr(1), WriteEntries: int64Ptr(1)}
	tests := []struct {
		name          string
		newFn         FunctionCost
		thresholds    Thresholds
		wantBrokenPct bool
		wantBrokenAbs bool
		wantMetric    string
		wantReason    string
		wantNoReason  bool
	}{
		{
			name:          "percentage limit",
			newFn:         FunctionCost{Name: "f", CPUInstructions: 1539, ReadBytes: 0, WriteBytes: 0, ReadEntries: int64Ptr(1), WriteEntries: int64Ptr(1)},
			thresholds:    Thresholds{MaxDeltaPct: 10},
			wantBrokenPct: true,
			wantMetric:    "CPUInstructions",
			wantReason:    "+53.90% > 10% (--max-delta-pct)",
		},

		{
			name:          "absolute limit only",
			newFn:         FunctionCost{Name: "f", CPUInstructions: 1500, ReadBytes: 0, WriteBytes: 0, ReadEntries: int64Ptr(1), WriteEntries: int64Ptr(1)},
			thresholds:    Thresholds{MaxIncrease: map[string]int64{"CPUInstructions": 100}},
			wantBrokenAbs: true,
			wantMetric:    "CPUInstructions",
			wantReason:    "+500 > 100 (--max-cpu-increase)",
		},
		{
			name:          "both limits",
			newFn:         FunctionCost{Name: "f", CPUInstructions: 1500, ReadBytes: 0, WriteBytes: 0, ReadEntries: int64Ptr(1), WriteEntries: int64Ptr(1)},
			thresholds:    Thresholds{MaxDeltaPct: 10, MaxIncrease: map[string]int64{"CPUInstructions": 100}},
			wantBrokenPct: true,
			wantBrokenAbs: true,
			wantMetric:    "CPUInstructions",
			wantReason:    "+50.00% > 10% (--max-delta-pct); +500 > 100 (--max-cpu-increase)",
		},
		{
			name:          "rise from zero",
			newFn:         FunctionCost{Name: "f", CPUInstructions: 1000, ReadBytes: 0, WriteBytes: 52, ReadEntries: int64Ptr(1), WriteEntries: int64Ptr(1)},
			thresholds:    Thresholds{MaxDeltaPct: 10},
			wantBrokenPct: true,
			wantMetric:    "WriteBytes",
			wantReason:    "rose from 0, above --max-delta-pct 10%",
		},
		{
			name:         "within every limit",
			newFn:        FunctionCost{Name: "f", CPUInstructions: 1000, ReadBytes: 0, WriteBytes: 0, ReadEntries: int64Ptr(1), WriteEntries: int64Ptr(1)},
			thresholds:   Thresholds{MaxDeltaPct: 10},
			wantMetric:   "CPUInstructions",
			wantNoReason: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := CompareSnapshots(&Snapshot{Functions: []FunctionCost{base}}, &Snapshot{Functions: []FunctionCost{tt.newFn}}, tt.thresholds)
			var cpu DiffResult
			for _, r := range results {
				if r.Metric == tt.wantMetric {
					cpu = r
					break
				}
			}
			assert.Equal(t, tt.wantBrokenPct, cpu.BrokenPct)
			assert.Equal(t, tt.wantBrokenAbs, cpu.BrokenAbsolute)
			assert.Equal(t, tt.wantBrokenPct || tt.wantBrokenAbs, cpu.Regression)
			reasons := strings.Join(regressionReasons(cpu), "; ")
			if tt.wantNoReason {
				assert.Empty(t, reasons)
				assert.Empty(t, FormatReasons(results, tt.thresholds))
				return
			}
			assert.Contains(t, reasons, tt.wantReason)
			assert.Contains(t, FormatReasons(results, tt.thresholds), "- f "+cpu.Metric+": "+reasons)
		})
	}
}

func TestFormatReasonsCapWarningAndLimits(t *testing.T) {
	res := DiffResult{FunctionName: "f", Metric: "ReadEntries", BaselineValue: 1, NewValue: 3, Delta: 2, AbsoluteCapPct: 0.75, HasCap: true, CapLimit: 400, CapWarning: true}
	out := FormatReasons([]DiffResult{res}, Thresholds{CapWarningPct: 0.5})
	assert.Contains(t, out, "Cap warnings:")
	assert.Contains(t, out, "f ReadEntries: 3 of 400 (0.75%), 397 left before the network limit (--cap-warning-pct 0.5%)")

	limits := FormatLimits(Thresholds{MaxDeltaPct: 10, CapWarningPct: 80, MaxIncrease: map[string]int64{"CPUInstructions": 100000}}, true)
	assert.Contains(t, limits, "--max-delta-pct 10%")
	assert.Contains(t, limits, "--max-cpu-increase 100,000")
	assert.Contains(t, limits, "--max-write-entries-increase off")
	assert.Contains(t, limits, "--cap-warning-pct 80%")
	assert.Contains(t, limits, "--fail-on-cap-warning on.")
}

func TestRunStderrReasons(t *testing.T) {
	dir := t.TempDir()
	old := `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 0, "write_bytes": 0, "read_entries": 1, "write_entries": 1}]}`
	newSnap := `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 2000, "read_bytes": 0, "write_bytes": 0, "read_entries": 1, "write_entries": 1}]}`
	base := writeFile(t, dir, "base.json", old)
	cur := writeFile(t, dir, "new.json", newSnap)
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	t.Run("percentage and absolute reasons on stderr", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run(context.Background(), []string{"--baseline", base, "--new", cur, "--rpc-url", rpc.URL, "--max-delta-pct", "10", "--max-cpu-increase", "500"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, got)
		assert.Contains(t, stderr.String(), "Failing: a cost limit was broken.")
		assert.Contains(t, stderr.String(), "f CPUInstructions: +100.00% > 10% (--max-delta-pct)")
		assert.Contains(t, stderr.String(), "+1,000 > 500 (--max-cpu-increase)")
		assert.Contains(t, stdout.String(), "Regression reasons:")
		assert.Contains(t, stdout.String(), "Limits in force:")
	})

	t.Run("cap warning reason on stderr with --fail-on-cap-warning", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run(context.Background(), []string{"--baseline", base, "--new", base, "--rpc-url", rpc.URL, "--cap-warning-pct", "0.0001", "--fail-on-cap-warning"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, got)
		assert.Contains(t, stderr.String(), "--fail-on-cap-warning is set.")
		assert.Contains(t, stderr.String(), "left (--cap-warning-pct 0.0001%)")
		assert.Contains(t, stdout.String(), "Cap warnings:")
	})
}

func TestExpectNetwork(t *testing.T) {
	dir := t.TempDir()
	snap := `{"schema_version": "2.0", "functions": []}`
	path := writeFile(t, dir, "snap.json", snap)
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()
	down := writeFile(t, dir, "fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`)

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
		wantStderr string
		emptyOut   bool
	}{
		{
			name:       "matching name",
			args:       []string{"--baseline", path, "--new", path, "--rpc-url", rpc.URL, "--expect-network", "testnet"},
			want:       exitOK,
			wantStdout: "**No changes** (0 functions)",
		},
		{
			name:       "matching passphrase",
			args:       []string{"--baseline", path, "--new", path, "--rpc-url", rpc.URL, "--expect-network", "Test SDF Network ; September 2015"},
			want:       exitOK,
			wantStdout: "**No changes** (0 functions)",
		},
		{
			name:       "mismatch",
			args:       []string{"--baseline", path, "--new", path, "--rpc-url", rpc.URL, "--expect-network", "mainnet"},
			want:       exitError,
			wantStderr: `Error: --expect-network "mainnet" does not match the RPC's network "testnet".`,
			emptyOut:   true,
		},
		{
			name:       "still checks against a fixture before simulation",
			args:       []string{"--baseline", path, "--fixture", down, "--rpc-url", rpc.URL, "--expect-network", "mainnet"},
			want:       exitError,
			wantStderr: `does not match the RPC's network "testnet"`,
			emptyOut:   true,
		},
		{
			name:       "check happens even when cap warnings are off",
			args:       []string{"--baseline", path, "--new", path, "--rpc-url", rpc.URL, "--cap-warning-pct", "0", "--expect-network", "mainnet"},
			want:       exitError,
			wantStderr: `does not match the RPC's network "testnet"`,
			emptyOut:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.emptyOut {
				assert.Empty(t, stdout.String())
			}
		})
	}
	require.FileExists(t, filepath.Join(dir, "snap.json"))
}
