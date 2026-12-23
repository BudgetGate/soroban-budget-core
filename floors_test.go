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

func TestFloors_CompareMetric(t *testing.T) {
	floor := Thresholds{MaxDeltaPct: 10, MinIncrease: map[string]int64{"WriteEntries": 1}}

	t.Run("rise at the floor is excused and says so", func(t *testing.T) {
		res := compareMetric("f", "WriteEntries", 2, 3, floor)
		assert.False(t, res.Regression)
		assert.False(t, res.BrokenPct)
		assert.True(t, res.PctExcused)
		assert.Equal(t, int64(1), res.FloorLimit)
		assert.Contains(t, diffStatus(res, false), "within floor")
		reasons := FormatReasons([]DiffResult{res}, floor)
		assert.Contains(t, reasons, "Small rises excused by floors:")
		assert.Contains(t, reasons, "--min-write-entries-increase")
	})

	t.Run("rise above the floor still regresses", func(t *testing.T) {
		res := compareMetric("f", "WriteEntries", 2, 4, floor)
		assert.True(t, res.Regression)
		assert.False(t, res.PctExcused)
	})

	t.Run("absolute limit still applies under a floor", func(t *testing.T) {
		th := Thresholds{MaxDeltaPct: 10, MinIncrease: map[string]int64{"WriteEntries": 5}, MaxIncrease: map[string]int64{"WriteEntries": 1}}
		res := compareMetric("f", "WriteEntries", 2, 4, th)
		assert.True(t, res.Regression)
		assert.True(t, res.BrokenAbsolute)
		assert.False(t, res.BrokenPct)
	})

	t.Run("default zero keeps today's behaviour", func(t *testing.T) {
		res := compareMetric("f", "WriteEntries", 2, 3, Thresholds{MaxDeltaPct: 10})
		assert.True(t, res.Regression)
		assert.False(t, res.PctExcused)
	})
}

func TestRun_Floors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	base := write("base.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":0,"write_bytes":0,"read_entries":1,"write_entries":2}]}`)
	next := write("new.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":0,"write_bytes":0,"read_entries":1,"write_entries":3}]}`)
	common := []string{"--baseline", base, "--new", next, "--cap-warning-pct", "0"}

	t.Run("floor excuses the +1 entry rise", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, common...), "--min-write-entries-increase", "1"), strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code, stderr.String())
		assert.Contains(t, stdout.String(), "OK (within floor)")
		assert.Contains(t, stdout.String(), "Small rises excused by floors:")
	})

	t.Run("without the floor the same rise fails", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), common, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stdout.String(), "REGRESSION")
	})

	t.Run("floor above the matching absolute limit exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, common...), "--min-write-entries-increase", "10", "--max-write-entries-increase", "5"), strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "--min-write-entries-increase must not exceed --max-write-entries-increase")
		assert.Empty(t, stdout.String())
	})

	t.Run("negative floor exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, common...), "--min-cpu-increase", "-1"), strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "Thresholds must not be negative.")
	})
}
