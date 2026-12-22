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

func TestFormatExplanations(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "f", Metric: "CPUInstructions", Regression: true},
		{FunctionName: "f", Metric: "ReadBytes", BaselineValue: 1, NewValue: 1},
		{FunctionName: "f", Metric: "WriteEntries", CapWarning: true},
	}
	out := FormatExplanations(results)
	assert.Contains(t, out, "### What the flagged metrics mean")
	assert.Contains(t, out, "**CPUInstructions**")
	assert.Contains(t, out, "What it counts:")
	assert.Contains(t, out, "What commonly raises it:")
	assert.Contains(t, out, "https://")
	assert.Contains(t, out, "**WriteEntries**")
	assert.NotContains(t, out, "**ReadBytes**")
}

func TestFormatExplanations_NothingToExplain(t *testing.T) {
	assert.Empty(t, FormatExplanations(nil))
	assert.Empty(t, FormatExplanations([]DiffResult{{Metric: "CPUInstructions"}, {Metric: "WriteEntries", Improved: true}}))
}

func TestRun_Explain(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	base := write("base.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":10,"write_bytes":10,"read_entries":1,"write_entries":1}]}`)
	regressed := write("regressed.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":2000,"read_bytes":10,"write_bytes":10,"read_entries":1,"write_entries":1}]}`)
	same := write("same.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":10,"write_bytes":10,"read_entries":1,"write_entries":1}]}`)
	args := func(newFile string, extra ...string) []string {
		return append([]string{"--baseline", base, "--new", newFile, "--cap-warning-pct", "0", "--explain"}, extra...)
	}

	t.Run("explains only the regressed metric", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args(regressed), strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		out := stdout.String()
		assert.Contains(t, out, "### What the flagged metrics mean")
		assert.Contains(t, out, "**CPUInstructions**")
		assert.NotContains(t, out, "**ReadBytes**")
		assert.NotContains(t, out, "**WriteEntries**")
	})

	t.Run("nothing to explain prints no section", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args(same), strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code, stderr.String())
		assert.NotContains(t, stdout.String(), "What the flagged metrics mean")
	})

	t.Run("off by default", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", regressed, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.NotContains(t, stdout.String(), "What the flagged metrics mean")
	})
}
