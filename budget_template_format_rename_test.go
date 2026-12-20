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
	if !strings.Contains(stdout.String(), "over budget: 250,000") {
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
	if !strings.Contains(out, "CPUInstructions 1,000 -> 1,500") || !strings.Contains(out, "ReadEntries not reported -> not reported") {
		t.Fatalf("expected the old and new values side by side, got:\n%s", out)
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

func TestLoadBudgetFileErrors(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name, body, want string
	}{
		{"trailing data", `{"schema_version":"1.0"} {}`, "unexpected data"},
		{"wrong version", `{"schema_version":"2.0"}`, "unsupported schema_version"},
		{"no version", `{}`, "unsupported schema_version"},
		{"empty name", `{"schema_version":"1.0","functions":{" ":{"cpu_instructions":1}}}`, "must not be empty"},
		{"negative default", `{"schema_version":"1.0","default":{"write_entries":-1}}`, "default.write_entries"},
		{"not json", `[`, "decode budget file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tt.name, " ", "_")+".json")
			if err := os.WriteFile(path, []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadBudgetFile(path); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want an error containing %q, got %v", tt.want, err)
			}
		})
	}
	if _, err := loadBudgetFile(filepath.Join(dir, "missing.json")); err == nil || !strings.Contains(err.Error(), "open budget file") {
		t.Fatalf("want an open error for a missing file, got %v", err)
	}
}

func TestBudgetCeilingLookup(t *testing.T) {
	one, two, three, four, five := int64(1), int64(2), int64(3), int64(4), int64(5)
	bf := &BudgetFile{
		Default:   &BudgetMetrics{CPUInstructions: &one, ReadBytes: &two, WriteBytes: &three, ReadEntries: &four, WriteEntries: &five},
		Functions: map[string]BudgetMetrics{"mint": {WriteEntries: &one}},
	}
	tests := []struct {
		fn, metric string
		want       int64
		ok         bool
	}{
		{"mint", "WriteEntries", 1, true},
		{"mint", "ReadEntries", 4, true},
		{"other", "CPUInstructions", 1, true},
		{"other", "ReadBytes", 2, true},
		{"other", "WriteBytes", 3, true},
		{"other", "Unknown", 0, false},
	}
	for _, tt := range tests {
		if got, ok := bf.ceilingFor(tt.fn, tt.metric); got != tt.want || ok != tt.ok {
			t.Errorf("ceilingFor(%q, %q) = %d, %v; want %d, %v", tt.fn, tt.metric, got, ok, tt.want, tt.ok)
		}
	}
	var none *BudgetFile
	if _, ok := none.ceilingFor("mint", "CPUInstructions"); ok {
		t.Error("a nil budget file has no ceilings")
	}
	if got, ok := (&BudgetFile{}).ceilingFor("mint", "CPUInstructions"); ok || got != 0 {
		t.Errorf("an empty budget file has no ceilings, got %d, %v", got, ok)
	}
}

func TestFormatTextAndTemplateRows(t *testing.T) {
	results := []DiffResult{
		{FunctionName: "gone", Removed: true},
		{FunctionName: "fresh", Metric: "CPUInstructions", Added: true, NewValue: 1234567},
		{FunctionName: "fresh", Metric: "ReadEntries", Added: true, Unavailable: true},
		{FunctionName: "mint", Metric: "CPUInstructions", BaselineValue: 2000, NewValue: 1000, Delta: -1000, DeltaPct: -50, Improved: true},
		{FunctionName: "mint", Metric: "WriteBytes", BaselineValue: 100, NewValue: 108, Delta: 8, DeltaPct: 8, Warning: true},
		{FunctionName: "swap", Metric: "CPUInstructions", BaselineValue: 100, NewValue: 200, Delta: 100, DeltaPct: 100, Regression: true, BrokenPct: true, Override: true},
	}
	text := FormatTextDiffs(results)
	for _, want := range []string{"1,234,567", "-1,000", "swap†", "gone"} {
		if !strings.Contains(text, want) {
			t.Errorf("text report misses %q:\n%s", want, text)
		}
	}
	report := buildTemplateReport(&Snapshot{Network: "testnet", CommitSHA: "a"}, &Snapshot{Network: "testnet", CommitSHA: "b"}, Thresholds{MaxDeltaPct: 10}, results)
	if len(report.Functions) != 4 || !report.Functions[0].Removed || !report.Functions[1].Added {
		t.Fatalf("unexpected template functions: %+v", report.Functions)
	}
	if report.Functions[2].Status == "ok" || report.Functions[3].Status == "ok" {
		t.Errorf("a warning and a regression must set the function's status: %+v", report.Functions)
	}
	if report.New.CommitSHA != "b" || report.Limits.MaxDeltaPct != 10 {
		t.Errorf("unexpected template metadata: %+v", report)
	}
	if _, err := renderReportTemplate(filepath.Join(t.TempDir(), "none.tmpl"), report); err == nil {
		t.Error("a missing template must be an error")
	}
	bad := filepath.Join(t.TempDir(), "parse.tmpl")
	if err := os.WriteFile(bad, []byte("{{ .Functions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderReportTemplate(bad, report); err == nil || !strings.Contains(err.Error(), "parse template") {
		t.Errorf("want a parse error, got %v", err)
	}
}

func TestRunFormatTemplateAndBudgetFlags(t *testing.T) {
	dir := t.TempDir()
	snapPath := filepath.Join(dir, "snap.json")
	if err := os.WriteFile(snapPath, []byte(`{"schema_version":"2.0","network":"testnet","functions":[{"name":"mint","cpu_instructions":291573,"read_bytes":10,"write_bytes":10}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--baseline", snapPath, "--new", snapPath, "--cap-warning-pct", "0"}
	tests := []struct {
		name string
		args []string
		code int
		out  string
	}{
		{"text", []string{"--format", "text"}, exitOK, "291,573"},
		{"template", []string{"--template", filepath.Join("examples", "report.tmpl")}, exitOK, "| mint | CPUInstructions | 291573 | 291573 |"},
		{"missing budget", []string{"--budget", filepath.Join(dir, "none.json")}, exitError, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), append(append([]string{}, base...), tt.args...), strings.NewReader(""), &stdout, &stderr)
			if code != tt.code || !strings.Contains(stdout.String(), tt.out) {
				t.Fatalf("code %d (want %d), stdout:\n%s\nstderr:\n%s", code, tt.code, stdout.String(), stderr.String())
			}
		})
	}
}
