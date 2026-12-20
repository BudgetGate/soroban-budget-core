package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBudgetFileCeilingsAndValidation(t *testing.T) {
	dir := t.TempDir()

	// Invalid unknown key -> error naming key
	badUnknown := filepath.Join(dir, "unknown.json")
	if err := os.WriteFile(badUnknown, []byte(`{"schema_version":"1.0","functions":{"mint":{"bogus":10}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadBudgetFile(badUnknown); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("expected error naming unknown key bogus, got %v", err)
	}

	// Negative value -> error naming key
	badNeg := filepath.Join(dir, "neg.json")
	if err := os.WriteFile(badNeg, []byte(`{"schema_version":"1.0","functions":{"mint":{"cpu_instructions":-5}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadBudgetFile(badNeg); err == nil || !strings.Contains(err.Error(), "cpu_instructions") {
		t.Fatalf("expected error naming cpu_instructions, got %v", err)
	}

	// Valid budget file: mint over budget, missing_fn warns on stderr
	budgetPath := filepath.Join(dir, "budget.json")
	if err := os.WriteFile(budgetPath, []byte(`{
		"schema_version": "1.0",
		"default": { "read_bytes": 1000 },
		"functions": {
			"mint": { "cpu_instructions": 250000 },
			"missing_fn": { "cpu_instructions": 100 }
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	basePath := filepath.Join(dir, "base.json")
	newPath := filepath.Join(dir, "new.json")
	snap := `{"schema_version":"2.0","network":"testnet","functions":[{"name":"mint","fixture_id":"f1","cpu_instructions":291573,"read_bytes":200,"write_bytes":80}]}`
	if err := os.WriteFile(basePath, []byte(snap), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte(snap), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", basePath, "--new", newPath, "--budget", budgetPath, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitRegression {
		t.Fatalf("expected exitRegression (1), got %d (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "over budget: 250000") {
		t.Fatalf("expected budget ceiling in output, got:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "missing_fn") {
		t.Fatalf("expected warning for missing_fn on stderr, got:\n%s", stderr.String())
	}
}

func TestRenameDetectionByFixtureID(t *testing.T) {
	base := &Snapshot{
		SchemaVersion: "2.0",
		Functions: []FunctionCost{
			{Name: "mint_v1", FixtureID: "fix_mint", CPUInstructions: 1000, ReadBytes: 100, WriteBytes: 50},
			{Name: "dup_a", FixtureID: "dup", CPUInstructions: 100},
			{Name: "dup_b", FixtureID: "dup", CPUInstructions: 100},
		},
	}
	cur := &Snapshot{
		SchemaVersion: "2.0",
		Functions: []FunctionCost{
			{Name: "mint_v2", FixtureID: "fix_mint", CPUInstructions: 1500, ReadBytes: 100, WriteBytes: 50},
			{Name: "dup_c", FixtureID: "dup", CPUInstructions: 100},
		},
	}
	results := CompareSnapshots(base, cur, Thresholds{MaxDeltaPct: 10})
	out := formatDiffs(results, true, false)
	if !strings.Contains(out, "mint_v1") || !strings.Contains(out, "mint_v2") || !strings.Contains(out, "rename") {
		t.Fatalf("expected rename note for mint_v1 -> mint_v2, got:\n%s", out)
	}
	if strings.Contains(out, "`dup_") {
		t.Fatalf("expected repeated fixture_id not to match as rename, got:\n%s", out)
	}
}

func TestFormatTextAndTemplate(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "mint 🚀", Metric: "CPUInstructions", BaselineValue: 291573, NewValue: 300000, Delta: 8427, DeltaPct: 2.89},
	}
	text := FormatTextDiffs(results)
	if !strings.Contains(text, "291,573") || !strings.Contains(text, "300,000") {
		t.Fatalf("expected grouped numbers in text format, got:\n%s", text)
	}
	if strings.Contains(text, "\x1b[") {
		t.Fatalf("expected no ANSI color codes in non-TTY text output, got:\n%s", text)
	}

	// Example template renders cleanly
	report := buildTemplateReport(&Snapshot{Network: "testnet"}, &Snapshot{Network: "testnet"}, Thresholds{MaxDeltaPct: 10}, results)
	rendered, err := renderReportTemplate(filepath.Join("examples", "report.tmpl"), report)
	if err != nil {
		t.Fatalf("render example template: %v", err)
	}
	if !strings.Contains(rendered, "mint 🚀") {
		t.Fatalf("expected rendered template to contain function name, got:\n%s", rendered)
	}

	// Bad template leaves stdout empty and exits 2
	dir := t.TempDir()
	badTmpl := filepath.Join(dir, "bad.tmpl")
	if err := os.WriteFile(badTmpl, []byte("{{ .NonExistentField }}"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(dir, "snap.json")
	if err := os.WriteFile(snapPath, []byte(`{"schema_version":"2.0","network":"testnet","functions":[{"name":"mint","cpu_instructions":1000,"read_bytes":10,"write_bytes":10}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", snapPath, "--new", snapPath, "--template", badTmpl, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitError {
		t.Fatalf("expected exitError (2) on bad template, got %d", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout on template error, got %q", stdout.String())
	}

	// Unknown --format exits 2
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--baseline", snapPath, "--new", snapPath, "--format", "yaml", "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitError || !strings.Contains(stderr.String(), "markdown or text") {
		t.Fatalf("expected exitError (2) with accepted formats, got %d stderr=%q", code, stderr.String())
	}
}
