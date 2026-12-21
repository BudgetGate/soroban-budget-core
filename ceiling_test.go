package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCeilingCompareSnapshots(t *testing.T) {
	readEntries := int64(5)
	writeEntries := int64(2)
	base := &Snapshot{
		Functions: []FunctionCost{
			{Name: "unchanged", CPUInstructions: 1000, ReadBytes: 200, WriteBytes: 100, ReadEntries: &readEntries, WriteEntries: &writeEntries},
		},
	}
	newSnap := &Snapshot{
		Functions: []FunctionCost{
			{Name: "unchanged", CPUInstructions: 1000, ReadBytes: 200, WriteBytes: 100, ReadEntries: &readEntries, WriteEntries: &writeEntries},
			{Name: "added_fn", CPUInstructions: 1500, ReadBytes: 200, WriteBytes: 100, ReadEntries: &readEntries, WriteEntries: &writeEntries},
		},
	}

	t.Run("value exactly at ceiling is not a regression", func(t *testing.T) {
		thresholds := Thresholds{
			MaxDeltaPct: 10,
			Ceilings: map[string]int64{
				"CPUInstructions": 1500,
				"ReadBytes":       200,
				"WriteBytes":      100,
				"ReadEntries":     5,
				"WriteEntries":    2,
			},
		}
		results := CompareSnapshots(base, newSnap, thresholds)
		for _, res := range results {
			assert.False(t, res.Regression, "expected no regression for %s %s", res.FunctionName, res.Metric)
			assert.False(t, res.BrokenCeiling)
		}
	})

	t.Run("unchanged and new functions above ceiling fail and report reasons", func(t *testing.T) {
		thresholds := Thresholds{
			MaxDeltaPct: 10,
			Ceilings: map[string]int64{
				"CPUInstructions": 900,
				"ReadEntries":     4,
			},
		}
		results := CompareSnapshots(base, newSnap, thresholds)

		var sawUnchangedCPU, sawAddedCPU, sawUnchangedEntries bool
		for _, res := range results {
			if res.FunctionName == "unchanged" && res.Metric == "CPUInstructions" {
				sawUnchangedCPU = true
				assert.True(t, res.Regression)
				assert.True(t, res.BrokenCeiling)
				assert.Equal(t, int64(900), res.CeilingLimit)
			}
			if res.FunctionName == "added_fn" && res.Metric == "CPUInstructions" {
				sawAddedCPU = true
				assert.True(t, res.Added)
				assert.True(t, res.Regression)
				assert.True(t, res.BrokenCeiling)
			}
			if res.FunctionName == "unchanged" && res.Metric == "ReadEntries" {
				sawUnchangedEntries = true
				assert.True(t, res.Regression)
				assert.True(t, res.BrokenCeiling)
			}
		}
		assert.True(t, sawUnchangedCPU)
		assert.True(t, sawAddedCPU)
		assert.True(t, sawUnchangedEntries)

		reasons := FormatReasons(results, thresholds)
		assert.Contains(t, reasons, "1,000 > 900 (--ceiling-cpu)")
		assert.Contains(t, reasons, "1,500 > 900 (--ceiling-cpu)")
		assert.Contains(t, reasons, "5 > 4 (--ceiling-read-entries)")
	})
}

func TestCeilingCLIRun(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.json")
	newPath := filepath.Join(dir, "new.json")
	snap := `{"schema_version":"2.0","network":"testnet","functions":[{"name":"transfer","cpu_instructions":1000,"read_bytes":200,"write_bytes":100,"read_entries":5,"write_entries":2}]}`
	require.NoError(t, os.WriteFile(basePath, []byte(snap), 0o644))
	require.NoError(t, os.WriteFile(newPath, []byte(snap), 0o644))

	t.Run("unchanged function above ceiling exits 1", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{
			"--baseline", basePath,
			"--new", newPath,
			"--cap-warning-pct", "0",
			"--ceiling-cpu", "900",
		}, bytes.NewReader(nil), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stdout.String(), "1,000 > 900 (--ceiling-cpu)")
	})

	t.Run("negative ceiling exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{
			"--baseline", basePath,
			"--new", newPath,
			"--cap-warning-pct", "0",
			"--ceiling-write-bytes", "-1",
		}, bytes.NewReader(nil), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "must not be negative")
	})

	t.Run("zero ceiling disables check", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{
			"--baseline", basePath,
			"--new", newPath,
			"--cap-warning-pct", "0",
			"--ceiling-cpu", "0",
		}, bytes.NewReader(nil), &stdout, &stderr)
		assert.Equal(t, exitOK, code)
	})
}
