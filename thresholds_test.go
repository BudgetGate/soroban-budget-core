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

func TestLoadThresholdsFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	tests := []struct {
		name    string
		file    string
		wantErr string
	}{
		{
			name: "valid",
			file: write("valid.json", `{"functions":{"transfer":{"max_delta_pct":5},"batch_mint":{"max_delta_pct":25,"max_cpu_increase":2000000,"cap_warning_pct":90,"max_read_bytes_increase":1,"max_write_bytes_increase":2,"max_read_entries_increase":3,"max_write_entries_increase":4}}}`),
		},
		{name: "empty", file: write("empty.json", `{"functions":{}}`)},
		{name: "unknown function key", file: write("typo.json", `{"functions":{"f":{"max_delta":5}}}`), wantErr: `unknown field "max_delta"`},
		{name: "unknown top-level key", file: write("top.json", `{"functions":{},"extra":true}`), wantErr: `unknown field "extra"`},
		{name: "invalid JSON", file: write("bad.json", `{bad`), wantErr: "decode thresholds file"},
		{name: "trailing data", file: write("trailing.json", `{"functions":{}} {}`), wantErr: "decode thresholds file"},
		{name: "wrong type", file: write("type.json", `{"functions":{"f":{"max_delta_pct":"5"}}}`), wantErr: "decode thresholds file"},
		{name: "fractional integer limit", file: write("fraction.json", `{"functions":{"f":{"max_cpu_increase":1.5}}}`), wantErr: "decode thresholds file"},
		{name: "negative percentage", file: write("negpct.json", `{"functions":{"f":{"max_delta_pct":-1}}}`), wantErr: "must not be negative"},
		{name: "negative absolute limit", file: write("negabs.json", `{"functions":{"f":{"max_cpu_increase":-1}}}`), wantErr: "must not be negative"},
		{name: "empty function name", file: write("emptyname.json", `{"functions":{"":{"max_delta_pct":5}}}`), wantErr: "function name must not be empty"},
		{name: "missing file", file: filepath.Join(dir, "missing.json"), wantErr: "open thresholds file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadThresholdsFile(tt.file)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			if tt.name == "valid" {
				require.Contains(t, got, "batch_mint")
				require.NotNil(t, got["batch_mint"].MaxCPUIncrease)
				assert.Equal(t, int64(2000000), *got["batch_mint"].MaxCPUIncrease)
				require.NotNil(t, got["batch_mint"].MaxDeltaPct)
				assert.Equal(t, float64(25), *got["batch_mint"].MaxDeltaPct)
				require.NotNil(t, got["transfer"].MaxDeltaPct)
				assert.Equal(t, float64(5), *got["transfer"].MaxDeltaPct)
			}
		})
	}
}

func TestThresholdsForFunction(t *testing.T) {
	overrides := map[string]FunctionOverrides{
		"transfer": {MaxDeltaPct: ptr(5.0)},
		"batch":    {MaxCPUIncrease: ptr(int64(2000000)), CapWarningPct: ptr(0.0)},
	}
	global := Thresholds{
		MaxDeltaPct:   10,
		CapWarningPct: 80,
		MaxIncrease:   map[string]int64{"CPUInstructions": 100, "ReadBytes": 50},
		Overrides:     overrides,
	}

	t.Run("unlisted falls back to global", func(t *testing.T) {
		got, ok := global.forFunction("other")
		assert.False(t, ok)
		assert.Equal(t, global.MaxDeltaPct, got.MaxDeltaPct)
		assert.Equal(t, global.MaxIncrease, got.MaxIncrease)
	})

	t.Run("listed key replaces only that key", func(t *testing.T) {
		got, ok := global.forFunction("transfer")
		require.True(t, ok)
		assert.Equal(t, 5.0, got.MaxDeltaPct)
		assert.Equal(t, 80.0, got.CapWarningPct)
		assert.Equal(t, int64(100), got.MaxIncrease["CPUInstructions"])
		assert.Equal(t, int64(50), got.MaxIncrease["ReadBytes"])
	})

	t.Run("absolute limit is copied, not mutated", func(t *testing.T) {
		got, ok := global.forFunction("batch")
		require.True(t, ok)
		assert.Equal(t, int64(2000000), got.MaxIncrease["CPUInstructions"])
		assert.Equal(t, int64(50), got.MaxIncrease["ReadBytes"])
		assert.Equal(t, 0.0, got.CapWarningPct)
		assert.Equal(t, int64(100), global.MaxIncrease["CPUInstructions"], "global map must stay unchanged")
	})
}

func TestCompareSnapshots_PerFunctionThresholds(t *testing.T) {
	fn := func(name string, cpu int64) FunctionCost {
		return FunctionCost{Name: name, CPUInstructions: cpu, ReadBytes: 100, WriteBytes: 100, ReadEntries: ptr(int64(1)), WriteEntries: ptr(int64(1))}
	}
	base := []FunctionCost{fn("transfer", 1000), fn("other", 1000)}

	tests := []struct {
		name       string
		thresholds Thresholds
		newCPU     int64
		wantReg    bool
		wantOver   bool
	}{
		{
			name:       "override tighter than global flag",
			thresholds: Thresholds{MaxDeltaPct: 50, Overrides: map[string]FunctionOverrides{"transfer": {MaxDeltaPct: ptr(5.0)}}},
			newCPU:     1200, // +20%: passes global 50, fails override 5
			wantReg:    true,
			wantOver:   true,
		},
		{
			name:       "override looser than global flag",
			thresholds: Thresholds{MaxDeltaPct: 5, Overrides: map[string]FunctionOverrides{"transfer": {MaxDeltaPct: ptr(50.0)}}},
			newCPU:     1200, // +20%: fails global 5, passes override 50
			wantReg:    false,
			wantOver:   true,
		},
		{
			name:       "partial override keeps global absolute limit",
			thresholds: Thresholds{MaxDeltaPct: 50, MaxIncrease: map[string]int64{"CPUInstructions": 100}, Overrides: map[string]FunctionOverrides{"transfer": {MaxDeltaPct: ptr(30.0)}}},
			newCPU:     1200, // +20% passes override, +200 exceeds inherited absolute 100
			wantReg:    true,
			wantOver:   true,
		},
		{
			name:       "partial override keeps global percentage limit",
			thresholds: Thresholds{MaxDeltaPct: 5, MaxIncrease: map[string]int64{"CPUInstructions": 5000}, Overrides: map[string]FunctionOverrides{"transfer": {MaxCPUIncrease: ptr(int64(5000))}}},
			newCPU:     1200, // +20% exceeds global 5 even though absolute limit is overridden
			wantReg:    true,
			wantOver:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newFns := []FunctionCost{fn("transfer", tt.newCPU), fn("other", 1000)}
			results := CompareSnapshots(&Snapshot{Functions: base}, &Snapshot{Functions: newFns}, tt.thresholds)
			require.Len(t, results, 10)
			cpu := results[0]
			assert.Equal(t, "transfer", cpu.FunctionName)
			assert.Equal(t, "CPUInstructions", cpu.Metric)
			assert.Equal(t, tt.wantReg, cpu.Regression)
			assert.Equal(t, tt.wantOver, cpu.Override)
			// other is not listed, so it must not be marked and stays at 0% change.
			assert.False(t, results[5].Override)
			assert.False(t, results[5].Regression)
		})
	}

	t.Run("cap warning override applies only to the listed function", func(t *testing.T) {
		big := []FunctionCost{
			{Name: "transfer", CPUInstructions: 350_000_000, ReadBytes: 1, WriteBytes: 1, ReadEntries: ptr(int64(1)), WriteEntries: ptr(int64(1))},
			{Name: "other", CPUInstructions: 350_000_000, ReadBytes: 1, WriteBytes: 1, ReadEntries: ptr(int64(1)), WriteEntries: ptr(int64(1))},
		}
		th := Thresholds{
			MaxDeltaPct: 10, CapWarningPct: 90, NetworkCaps: testnetCaps(),
			Overrides: map[string]FunctionOverrides{"transfer": {CapWarningPct: ptr(0.1)}},
		}
		results := CompareSnapshots(&Snapshot{Functions: big}, &Snapshot{Functions: big}, th)
		require.Len(t, results, 10)
		assert.True(t, results[0].CapWarning)
		assert.True(t, results[0].Override)
		assert.False(t, results[5].CapWarning)
		assert.False(t, results[5].Override)
	})

	t.Run("added and unavailable rows are marked too", func(t *testing.T) {
		added := FunctionCost{Name: "transfer", CPUInstructions: 1, ReadBytes: 1, WriteBytes: 1}
		th := Thresholds{MaxDeltaPct: 10, Overrides: map[string]FunctionOverrides{"transfer": {MaxDeltaPct: ptr(5.0)}}}
		results := CompareSnapshots(&Snapshot{}, &Snapshot{Functions: []FunctionCost{added}}, th)
		require.Len(t, results, 5)
		for _, r := range results {
			assert.True(t, r.Override)
		}
	})
}

func TestFormatDiffs_MarksOverride(t *testing.T) {
	plain := FormatDiffs([]DiffResult{{FunctionName: "transfer", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1, HasCap: true}})
	assert.NotContains(t, plain, "†")

	marked := FormatDiffs([]DiffResult{
		{FunctionName: "transfer", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 2, Delta: 1, DeltaPct: 100, Regression: true, HasCap: true, Override: true},
		{FunctionName: "other", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1, HasCap: true},
	})
	assert.Contains(t, marked, "| transfer† | CPUInstructions |")
	assert.Contains(t, marked, "| other | CPUInstructions |")
	assert.Contains(t, marked, "† Judged with per-function thresholds from --thresholds.")
}

func TestRunPerFunctionThresholds(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	same := writeFile(t, dir, "same.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	regressed := writeFile(t, dir, "regressed.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	write := func(name, content string) string { return writeFile(t, dir, name, content) }

	looser := write("looser.json", `{"functions":{"f":{"max_delta_pct":150}}}`)
	fixtureLooser := write("fixture-looser.json", `{"functions":{"f":{"max_delta_pct":100000}}}`)
	tighter := write("tighter.json", `{"functions":{"f":{"max_delta_pct":5}}}`)
	partial := write("partial.json", `{"functions":{"f":{"max_delta_pct":150}}}`)
	capOverride := write("cap.json", `{"functions":{"f":{"cap_warning_pct":0.0001}}}`)
	unknownName := write("unknown-name.json", `{"functions":{"ghost":{"max_delta_pct":5}}}`)
	unknownKey := write("unknown-key.json", `{"functions":{"f":{"max_delta":5}}}`)
	negative := write("negative.json", `{"functions":{"f":{"max_delta_pct":-1}}}`)
	badJSON := write("bad.json", `{bad`)
	missing := filepath.Join(dir, "missing.json")

	rpc := paddingRPC(t, 91406, 50000)
	defer rpc.Close()

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout []string
		wantStderr []string
	}{
		{
			name:       "override looser than the global flag passes",
			args:       []string{"--baseline", base, "--new", regressed, "--cap-warning-pct", "0", "--thresholds", looser},
			want:       exitOK,
			wantStdout: []string{"| f† | CPUInstructions |", "† Judged with per-function thresholds from --thresholds."},
		},
		{
			name:       "override tighter than the global flag regresses",
			args:       []string{"--baseline", base, "--new", regressed, "--cap-warning-pct", "0", "--max-delta-pct", "150", "--thresholds", tighter},
			want:       exitRegression,
			wantStdout: []string{"| f† | CPUInstructions |", "❌ REGRESSION"},
		},
		{
			name:       "partial override falls back to the global absolute limit",
			args:       []string{"--baseline", base, "--new", regressed, "--cap-warning-pct", "0", "--max-delta-pct", "0", "--max-cpu-increase", "500", "--thresholds", partial},
			want:       exitRegression,
			wantStdout: []string{"| f† | CPUInstructions |", "❌ REGRESSION"},
		},
		{
			name:       "override can enable a cap warning when the global level is 0",
			args:       []string{"--baseline", base, "--new", same, "--cap-warning-pct", "0", "--rpc-url", rpc.URL, "--thresholds", capOverride},
			want:       exitOK,
			wantStdout: []string{"| f† | CPUInstructions |", "⚠️ CAP WARNING"},
		},
		{
			name:       "name in neither snapshot warns only",
			args:       []string{"--baseline", base, "--new", same, "--cap-warning-pct", "0", "--thresholds", unknownName},
			want:       exitOK,
			wantStderr: []string{`Warning: thresholds file has entries for functions not in either snapshot: "ghost".`},
		},
		{
			name:       "unknown key exits 2",
			args:       []string{"--baseline", base, "--new", regressed, "--thresholds", unknownKey},
			want:       exitError,
			wantStderr: []string{"Error reading thresholds file", "max_delta"},
		},
		{
			name:       "negative value exits 2",
			args:       []string{"--baseline", base, "--new", regressed, "--thresholds", negative},
			want:       exitError,
			wantStderr: []string{"Error reading thresholds file", "must not be negative"},
		},
		{
			name:       "invalid JSON exits 2",
			args:       []string{"--baseline", base, "--new", regressed, "--thresholds", badJSON},
			want:       exitError,
			wantStderr: []string{"Error reading thresholds file", "decode thresholds file"},
		},
		{
			name:       "missing file exits 2",
			args:       []string{"--baseline", base, "--new", regressed, "--thresholds", missing},
			want:       exitError,
			wantStderr: []string{"Error reading thresholds file", "open thresholds file"},
		},
		{
			name:       "works with --fixture",
			args:       []string{"--baseline", base, "--fixture", write("fixture.json", `[{"name":"f","fixture_id":"t","xdr":"AAAA"}]`), "--rpc-url", rpc.URL, "--thresholds", fixtureLooser},
			want:       exitOK,
			wantStdout: []string{"| f† | CPUInstructions |", "† Judged with per-function thresholds from --thresholds."},
			wantStderr: []string{"Measuring 1/1: f"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			for _, w := range tt.wantStdout {
				assert.Contains(t, stdout.String(), w)
			}
			for _, w := range tt.wantStderr {
				assert.Contains(t, stderr.String(), w)
			}
			if tt.want == exitError {
				assert.Empty(t, stdout.String())
			}
			if tt.name != "name in neither snapshot warns only" && tt.wantStdout == nil && tt.want != exitError {
				assert.NotContains(t, stdout.String(), "†")
			}
		})
	}

	t.Run("no --thresholds leaves the report unchanged", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run(context.Background(), []string{"--baseline", base, "--new", regressed, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, got)
		assert.NotContains(t, stdout.String(), "†")
		assert.NotContains(t, stdout.String(), "Judged with per-function")
		assert.False(t, strings.Contains(stderr.String(), "thresholds file"))
	})
}
