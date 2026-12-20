package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompactLayoutMixedStatuses(t *testing.T) {
	re := int64(4)
	we := int64(2)
	base := &Snapshot{
		Functions: []FunctionCost{
			{Name: "mixed_fn", CPUInstructions: 1000, ReadBytes: 1000, WriteBytes: 500, ReadEntries: &re, WriteEntries: &we},
			{Name: "removed_fn", CPUInstructions: 500, ReadBytes: 100, WriteBytes: 100},
		},
	}
	newSnap := &Snapshot{
		Functions: []FunctionCost{
			// CPU regressed (+50%), ReadBytes improved (-50%), WriteBytes unchanged
			{Name: "mixed_fn", CPUInstructions: 1500, ReadBytes: 500, WriteBytes: 500, ReadEntries: &re, WriteEntries: nil},
			{Name: "added_fn", CPUInstructions: 200, ReadBytes: 100, WriteBytes: 50},
		},
	}

	results := CompareSnapshots(base, newSnap, Thresholds{MaxDeltaPct: 10, ImprovementPct: 5})
	out := formatCompactDiffs(results, true)

	lines := strings.Split(strings.TrimSpace(out), "\n")
	// Header + separator + 3 functions (mixed_fn, added_fn, removed_fn)
	require.Len(t, lines, 5)
	assert.Contains(t, lines[2], "mixed_fn")
	assert.Contains(t, lines[2], "1,500 (+50.0%)")
	assert.Contains(t, lines[2], "500 (-50.0%)")
	assert.Contains(t, lines[2], "REGRESSION")
	assert.Contains(t, lines[3], "added_fn")
	assert.Contains(t, lines[3], "NEW")
	assert.Contains(t, lines[4], "removed_fn")
	assert.Contains(t, lines[4], "REMOVED")
}

func TestCSVReportFormatAndFormulaNeutralization(t *testing.T) {
	results := []DiffResult{
		{
			FunctionName:  "=cmd|calc",
			Metric:        "CPUInstructions",
			BaselineValue: 0,
			NewValue:      500,
			Delta:         500,
			RiseFromZero:  true,
			Regression:    true,
			BrokenPct:     true,
			PctLimit:      10,
		},
		{
			FunctionName: "+evil",
			Metric:       "ReadBytes",
			Unavailable:  true,
		},
		{
			FunctionName: "-minus",
			Metric:       "WriteBytes",
			Added:        true,
			NewValue:     300,
		},
		{
			FunctionName: "@at",
			Metric:       "ReadEntries",
			Removed:      true,
		},
	}

	raw, err := formatReportCSV(results)
	require.NoError(t, err)

	r := csv.NewReader(bytes.NewReader(raw))
	records, err := r.ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 5)

	assert.Equal(t, []string{"function", "metric", "baseline", "new", "delta", "change_pct", "cap_pct", "status"}, records[0])
	// Rise from zero: empty change_pct, neutralized leading '='
	assert.Equal(t, "'=cmd|calc", records[1][0])
	assert.Equal(t, "", records[1][5])
	assert.Equal(t, "REGRESSION", records[1][7])
	// Unavailable: empty numeric cells, neutralized leading '+'
	assert.Equal(t, "'+evil", records[2][0])
	assert.Equal(t, "", records[2][2])
	assert.Equal(t, "", records[2][3])
	assert.Equal(t, "NOT REPORTED", records[2][7])
	// Added: empty baseline/delta/change_pct, neutralized leading '-'
	assert.Equal(t, "'-minus", records[3][0])
	assert.Equal(t, "", records[3][2])
	assert.Equal(t, "300", records[3][3])
	assert.Equal(t, "NEW", records[3][7])
	// Removed: neutralized leading '@'
	assert.Equal(t, "'@at", records[4][0])
	assert.Equal(t, "REMOVED", records[4][7])
}

func TestJUnitReportXML(t *testing.T) {
	results := []DiffResult{
		{
			FunctionName:  "transfer",
			Metric:        "CPUInstructions",
			BaselineValue: 1000,
			NewValue:      1500,
			Delta:         500,
			DeltaPct:      50,
			Regression:    true,
			BrokenPct:     true,
			PctLimit:      10,
		},
		{
			FunctionName: "transfer",
			Metric:       "ReadEntries",
			Unavailable:  true,
		},
		{
			FunctionName: "mint",
			Metric:       "CPUInstructions",
			Added:        true,
			NewValue:     400,
		},
		{
			FunctionName: "old_fn",
			Removed:      true,
		},
	}

	raw, err := formatReportJUnit(results)
	require.NoError(t, err)

	var doc junitTestSuites
	require.NoError(t, xml.Unmarshal(raw, &doc))
	require.Len(t, doc.Suites, 1)
	suite := doc.Suites[0]
	assert.Equal(t, 4, suite.Tests)
	assert.Equal(t, 1, suite.Failures)
	assert.Equal(t, 1, suite.Skipped)

	require.NotNil(t, suite.TestCases[0].Failure)
	assert.Contains(t, suite.TestCases[0].Failure.Text, "baseline=1000")
	assert.Contains(t, suite.TestCases[0].Failure.Text, "new=1500")
	assert.Contains(t, suite.TestCases[0].Failure.Message, "--max-delta-pct")
	require.NotNil(t, suite.TestCases[1].Skipped)
	assert.Nil(t, suite.TestCases[2].Failure)
	assert.Contains(t, suite.TestCases[2].SystemOut, "new function")
	assert.Nil(t, suite.TestCases[3].Failure)
	assert.Contains(t, suite.TestCases[3].SystemOut, "removed function")
}

func TestHTMLReportEscapingAndSelfContained(t *testing.T) {
	snap := &Snapshot{
		SchemaVersion: "2.0",
		Network:       "testnet",
		CommitSHA:     "deadbeef",
		GeneratedAt:   "2026-12-20T00:00:00Z",
	}
	results := []DiffResult{
		{
			FunctionName:  "<script>alert(1)</script>",
			Metric:        "CPUInstructions",
			BaselineValue: 1000,
			NewValue:      1200,
			Delta:         200,
			DeltaPct:      20,
			Regression:    true,
			BrokenPct:     true,
			PctLimit:      10,
		},
	}

	raw, err := formatReportHTML(snap, results, Thresholds{MaxDeltaPct: 10}, false, "")
	require.NoError(t, err)
	html := string(raw)

	assert.NotContains(t, html, "<script>")
	assert.Contains(t, html, "&lt;script&gt;alert(1)&lt;/script&gt;")
	assert.Contains(t, html, "prefers-color-scheme: dark")
	assert.NotContains(t, html, "http://")
	assert.NotContains(t, html, "https://")
	assert.Contains(t, html, "deadbeef")
	assert.Contains(t, html, "testnet")
	assert.Contains(t, html, "2026-12-20T00:00:00Z")
}

func TestCLILayoutAndReportOutputs(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "base.json")
	newPath := filepath.Join(dir, "new.json")
	csvPath := filepath.Join(dir, "report.csv")
	junitPath := filepath.Join(dir, "junit.xml")
	htmlPath := filepath.Join(dir, "report.html")

	baseJSON := `{"schema_version":"2.0","network":"testnet","functions":[{"name":"transfer","cpu_instructions":1000,"read_bytes":200,"write_bytes":100}]}`
	newJSON := `{"schema_version":"2.0","network":"testnet","commit_sha":"abc123","generated_at":"2026-12-20T00:00:00Z","functions":[{"name":"transfer","cpu_instructions":1500,"read_bytes":200,"write_bytes":100}]}`
	require.NoError(t, os.WriteFile(basePath, []byte(baseJSON), 0o644))
	require.NoError(t, os.WriteFile(newPath, []byte(newJSON), 0o644))

	t.Run("invalid layout exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{
			"--baseline", basePath,
			"--new", newPath,
			"--cap-warning-pct", "0",
			"--layout", "bogus",
		}, bytes.NewReader(nil), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "--layout must be full or compact")
	})

	t.Run("unwritable csv path exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{
			"--baseline", basePath,
			"--new", newPath,
			"--cap-warning-pct", "0",
			"--output-report-csv", dir, // directory, not a file
		}, bytes.NewReader(nil), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "Error writing --output-report-csv")
	})

	t.Run("compact layout with csv, junit, and html outputs", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{
			"--baseline", basePath,
			"--new", newPath,
			"--cap-warning-pct", "0",
			"--layout", "compact",
			"--output-report-csv", csvPath,
			"--output-junit", junitPath,
			"--output-report-html", htmlPath,
		}, bytes.NewReader(nil), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stdout.String(), "1,500 (+50.0%)")
		assert.FileExists(t, csvPath)
		assert.FileExists(t, junitPath)
		assert.FileExists(t, htmlPath)
	})
}
