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

func TestCompactLayoutOnlyWithMarkdown(t *testing.T) {
	dir := t.TempDir()
	snapPath := filepath.Join(dir, "snap.json")
	if err := os.WriteFile(snapPath, []byte(`{"schema_version":"2.0","network":"testnet","functions":[{"name":"mint","cpu_instructions":1000,"read_bytes":10,"write_bytes":10}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		code int
	}{
		{"compact markdown", []string{"--layout", "compact"}, exitOK},
		{"compact text", []string{"--layout", "compact", "--format", "text"}, exitError},
		{"compact template", []string{"--layout", "compact", "--template", filepath.Join("examples", "report.tmpl")}, exitError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"--baseline", snapPath, "--new", snapPath, "--cap-warning-pct", "0"}, tt.args...)
			if code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr); code != tt.code {
				t.Fatalf("code %d, want %d; stderr: %s", code, tt.code, stderr.String())
			}
		})
	}
}

// Every kind of row through every report writer: unknown values stay empty, statuses stay
// plain, and the counts match.
func TestReportWritersEveryRowKind(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "gone", Removed: true},
		{FunctionName: "broken", Failed: true},
		{FunctionName: "mint", Metric: "ReadEntries", Unavailable: true},
		{FunctionName: "fresh", Metric: "CPUInstructions", Added: true, NewValue: 500, HasCap: true, AbsoluteCapPct: 0.5},
		{FunctionName: "mint", Metric: "WriteBytes", BaselineValue: 0, NewValue: 64, Delta: 64, RiseFromZero: true, Regression: true, BrokenAbsolute: true, AbsLimit: 10, HasCap: true, AbsoluteCapPct: 0.1},
		{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 100, NewValue: 108, Delta: 8, DeltaPct: 8, Warning: true, CapWarning: true, Override: true},
		{FunctionName: "swap", Metric: "CPUInstructions", BaselineValue: 200, NewValue: 100, Delta: -100, DeltaPct: -50, Improved: true},
		{FunctionName: "+evil", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1},
	}

	csvOut, err := formatReportCSV(results)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(csvOut)), "\n")
	if len(lines) != len(results)+1 {
		t.Fatalf("want %d CSV lines, got %d:\n%s", len(results)+1, len(lines), csvOut)
	}
	for _, want := range []string{"gone,,,,,,,", "fresh,CPUInstructions,,500,,,0.50,", "mint,WriteBytes,0,64,64,,0.10,", "'+evil,"} {
		if !strings.Contains(string(csvOut), want) {
			t.Errorf("CSV misses %q:\n%s", want, csvOut)
		}
	}
	if strings.ContainsAny(string(csvOut), "✅❌⚠🆕🗑") {
		t.Errorf("CSV statuses must be plain words:\n%s", csvOut)
	}

	junit, err := formatReportJUnit(results)
	if err != nil {
		t.Fatal(err)
	}
	var doc junitTestSuites
	if err := xml.Unmarshal(junit, &doc); err != nil {
		t.Fatalf("JUnit does not parse: %v", err)
	}
	if s := doc.Suites[0]; s.Tests != len(results) || s.Failures != 1 || s.Skipped != 2 {
		t.Errorf("JUnit counts: tests %d failures %d skipped %d", s.Tests, s.Failures, s.Skipped)
	}

	html, err := formatReportHTML(&Snapshot{Network: "testnet", CommitSHA: "abc", GeneratedAt: "2026-12-20T00:00:00Z"}, results, Thresholds{MaxDeltaPct: 10}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`class="regression"`, `class="warning"`, `class="improved"`, "from 0", "-50.00%", "0.50%"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("HTML misses %q", want)
		}
	}

	compact := formatCompactDiffs(results, false)
	for _, want := range []string{"64 (from 0)", "100 (-50.0%)"} {
		if !strings.Contains(compact, want) {
			t.Errorf("compact misses %q:\n%s", want, compact)
		}
	}
	notReported := formatCompactDiffs([]DiffResult{{FunctionName: "x", Metric: "ReadEntries", Unavailable: true}}, true)
	if !strings.Contains(notReported, "NOT REPORTED") {
		t.Errorf("a function with no value must read not reported:\n%s", notReported)
	}
}

func TestReportWritersUnwritablePath(t *testing.T) {
	// A directory cannot be replaced by a report file.
	path := t.TempDir()
	results := []DiffResult{{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 1, NewValue: 1}}
	for name, write := range map[string]func() error{
		"csv":   func() error { return writeReportCSV(path, results) },
		"junit": func() error { return writeReportJUnit(path, results) },
		"html":  func() error { return writeReportHTML(path, &Snapshot{}, results, Thresholds{}, false, "") },
	} {
		if err := write(); err == nil {
			t.Errorf("%s: writing over a directory must fail", name)
		}
	}
}
