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

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	return p
}

func TestValidateCommand(t *testing.T) {
	valid := writeTemp(t, "valid.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`)
	badSchema := writeTemp(t, "bad-schema.json", `{"schema_version":"3.0","functions":[]}`)
	dup := writeTemp(t, "dup.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0},{"name":"f","cpu_instructions":2,"read_bytes":0,"write_bytes":0}]}`)
	both := writeTemp(t, "both.json", `{"schema_version":"9.0","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0},{"name":"f","cpu_instructions":2,"read_bytes":0,"write_bytes":0}]}`)
	badJSON := writeTemp(t, "bad.json", `{`)

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout []string
		wantStderr []string
	}{
		{name: "valid", args: []string{"validate", valid}, want: exitOK, wantStdout: []string{"ok\t" + valid}},
		{name: "unknown schema", args: []string{"validate", badSchema}, want: exitError, wantStdout: []string{"invalid\t" + badSchema, "unsupported snapshot schema_version"}},
		{name: "duplicate name", args: []string{"validate", dup}, want: exitError, wantStdout: []string{"invalid\t" + dup, `duplicate function name(s): "f"`}},
		{name: "reports every problem", args: []string{"validate", both}, want: exitError, wantStdout: []string{"invalid	" + both, "unsupported snapshot schema_version", `duplicate function name(s): "f"`}},
		{name: "invalid json", args: []string{"validate", badJSON}, want: exitError, wantStdout: []string{"invalid\t" + badJSON, "unexpected EOF"}},
		{name: "multiple files", args: []string{"validate", valid, badSchema}, want: exitError, wantStdout: []string{"ok\t" + valid, "invalid\t" + badSchema}},
		{name: "missing arg", args: []string{"validate"}, want: exitError, wantStderr: []string{"validate needs at least one snapshot file"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout=%q stderr=%q", stdout.String(), stderr.String())
			for _, w := range tt.wantStdout {
				assert.Contains(t, stdout.String(), w)
			}
			for _, w := range tt.wantStderr {
				assert.Contains(t, stderr.String(), w)
			}
		})
	}
}

func TestMergeCommand(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.json")
	b := filepath.Join(dir, "b.json")
	out := filepath.Join(dir, "merged.json")
	require.NoError(t, os.WriteFile(a, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"abc","functions":[{"name":"fa","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`), 0o644))
	require.NoError(t, os.WriteFile(b, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-02-01T00:00:00Z","commit_sha":"abc","functions":[{"name":"fb","cpu_instructions":2,"read_bytes":0,"write_bytes":0}]}`), 0o644))

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"merge", a, b, "--output", out}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, "stderr=%s", stderr.String())
	assert.Contains(t, stdout.String(), "merged 2 snapshots (2 functions)")

	merged, code := readSnapshot("merged", out, strings.NewReader(""), &stderr)
	require.Equal(t, exitOK, code)
	assert.Equal(t, "2.0", merged.SchemaVersion)
	assert.Equal(t, "testnet", merged.Network)
	assert.Equal(t, "abc", merged.CommitSHA)
	assert.Equal(t, "2026-02-01T00:00:00Z", merged.GeneratedAt) // latest
	require.Len(t, merged.Functions, 2)
	assert.Equal(t, "fa", merged.Functions[0].Name)
	assert.Equal(t, "fb", merged.Functions[1].Name)
}

func TestMergeCommandConflicts(t *testing.T) {
	dir := t.TempDir()
	base := `{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"abc","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`
	a := filepath.Join(dir, "a.json")
	b := filepath.Join(dir, "b.json")
	require.NoError(t, os.WriteFile(a, []byte(base), 0o644))
	require.NoError(t, os.WriteFile(b, []byte(base), 0o644))

	t.Run("duplicate names refused", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"merge", a, b, "--output", filepath.Join(dir, "out.json")}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "duplicate function names")
	})

	t.Run("prefix makes names unique", func(t *testing.T) {
		out := filepath.Join(dir, "pref.json")
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"merge", a, b, "--output", out, "--prefix"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, "stderr=%s", stderr.String())
		merged, c := readSnapshot("merged", out, strings.NewReader(""), &stderr)
		require.Equal(t, exitOK, c)
		require.Len(t, merged.Functions, 2)
		assert.Equal(t, "a.f", merged.Functions[0].Name)
		assert.Equal(t, "b.f", merged.Functions[1].Name)
	})

	t.Run("network mismatch", func(t *testing.T) {
		b2 := filepath.Join(dir, "b2.json")
		require.NoError(t, os.WriteFile(b2, []byte(`{"schema_version":"2.0","network":"mainnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"abc","functions":[{"name":"g","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`), 0o644))
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"merge", a, b2, "--output", filepath.Join(dir, "o2.json")}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "different networks")
	})

	t.Run("commit mismatch", func(t *testing.T) {
		b2 := filepath.Join(dir, "b3.json")
		require.NoError(t, os.WriteFile(b2, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"def","functions":[{"name":"g","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`), 0o644))
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"merge", a, b2, "--output", filepath.Join(dir, "o3.json")}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "different commit_sha")
	})
}

func TestHistoryAppendAndReport(t *testing.T) {
	dir := t.TempDir()
	hist := filepath.Join(dir, "history.json")
	s1 := filepath.Join(dir, "s1.json")
	s2 := filepath.Join(dir, "s2.json")
	s3 := filepath.Join(dir, "s3.json")
	for name, content := range map[string]string{
		s1: `{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"c1","functions":[{"name":"transfer","cpu_instructions":100,"read_bytes":10,"write_bytes":5,"read_entries":1,"write_entries":1}]}`,
		s2: `{"schema_version":"2.0","network":"testnet","generated_at":"2026-02-01T00:00:00Z","commit_sha":"c2","functions":[{"name":"transfer","cpu_instructions":150,"read_bytes":10,"write_bytes":5,"read_entries":1,"write_entries":1}]}`,
		s3: `{"schema_version":"2.0","network":"testnet","generated_at":"2026-03-01T00:00:00Z","commit_sha":"c3","functions":[{"name":"transfer","cpu_instructions":200,"read_bytes":10,"write_bytes":5,"read_entries":1,"write_entries":1}]}`,
	} {
		require.NoError(t, os.WriteFile(name, []byte(content), 0o644))
	}

	var stdout, stderr bytes.Buffer
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "append", "--history", hist, s1}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "append", "--history", hist, s2}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "append", "--history", hist, s3}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "3 snapshots")

	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "report", hist}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	out := stdout.String()
	assert.Contains(t, out, "History report: 3 snapshots")
	assert.Contains(t, out, "| transfer | CPUInstructions | 100 | 200 | +100 (+100.00%) |  |")
	assert.Contains(t, out, "| transfer | ReadBytes | 10 | 10 | 0 (0.00%) |  |")
}

func TestHistoryAppendLimitAndInvalid(t *testing.T) {
	dir := t.TempDir()
	hist := filepath.Join(dir, "history.json")
	s := filepath.Join(dir, "s.json")
	require.NoError(t, os.WriteFile(s, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"c1","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`), 0o644))
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "append", "--history", hist, s, "--limit", "1"}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "append", "--history", hist, s, "--limit", "1"}, strings.NewReader(""), &stdout, &stderr), stderr.String())

	h, err := readHistoryFile(hist)
	require.NoError(t, err)
	assert.Len(t, h.Snapshots, 1)

	// invalid existing history is not overwritten
	bad := filepath.Join(dir, "bad.json")
	require.NoError(t, os.WriteFile(bad, []byte("{"), 0o644))
	stdout.Reset()
	stderr.Reset()
	code := run(context.Background(), []string{"history", "append", "--history", bad, s}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr.String(), "Error reading history")
	got, _ := os.ReadFile(bad)
	assert.Equal(t, "{", string(got))
}

func TestHistoryReportSinceAndNetworkMismatch(t *testing.T) {
	dir := t.TempDir()
	hist := filepath.Join(dir, "history.json")
	require.NoError(t, os.WriteFile(hist, []byte(`{"snapshots":[
{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"c1","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0,"read_entries":1,"write_entries":0}]},
{"schema_version":"2.0","network":"testnet","generated_at":"2026-02-01T00:00:00Z","commit_sha":"c2","functions":[{"name":"f","cpu_instructions":2,"read_bytes":0,"write_bytes":0,"read_entries":1,"write_entries":0}]}
]}`), 0o644))

	var stdout, stderr bytes.Buffer
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "report", hist, "--since", "c2"}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "History report: 1 snapshots")
	assert.Contains(t, stdout.String(), "| f | CPUInstructions | 2 | 2 | 0 (0.00%) |  |")

	stdout.Reset()
	stderr.Reset()
	code := run(context.Background(), []string{"history", "report", hist, "--since", "nope"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr.String(), "No snapshot found matching --since")

	badNet := filepath.Join(dir, "badnet.json")
	require.NoError(t, os.WriteFile(badNet, []byte(`{"snapshots":[
{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"c1","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]},
{"schema_version":"2.0","network":"mainnet","generated_at":"2026-02-01T00:00:00Z","commit_sha":"c2","functions":[{"name":"f","cpu_instructions":2,"read_bytes":0,"write_bytes":0}]}
]}`), 0o644))
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"history", "report", badNet}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr.String(), "multiple networks")
}

func TestHistoryAppendLimitAndStdin(t *testing.T) {
	dir := t.TempDir()
	snap := writeFile(t, dir, "s.json", `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-12-01T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 1, "read_bytes": 1, "write_bytes": 1}]}`)
	hist := filepath.Join(dir, "history.json")
	var stdout, stderr bytes.Buffer
	assert.Equal(t, exitError, run(context.Background(), []string{"history", "append", "--history", hist, "--limit", "0", snap}, strings.NewReader(""), &stdout, &stderr))
	assert.Contains(t, stderr.String(), "--limit must be at least 1.")
	_, err := os.Stat(hist)
	assert.True(t, os.IsNotExist(err), "a refused run writes no history")

	data, err := os.ReadFile(snap)
	require.NoError(t, err)
	for range 3 {
		stdout.Reset()
		stderr.Reset()
		require.Equal(t, exitOK, run(context.Background(), []string{"history", "append", "--history", hist, "--limit", "2", "-"}, strings.NewReader(string(data)), &stdout, &stderr), stderr.String())
	}
	h, err := readHistoryFile(hist)
	require.NoError(t, err)
	assert.Len(t, h.Snapshots, 2)

	bad := writeFile(t, dir, "bad-history.json", `{"snapshots": [{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": -1, "read_bytes": 1, "write_bytes": 1}]}]}`)
	before, err := os.ReadFile(bad)
	require.NoError(t, err)
	stderr.Reset()
	assert.Equal(t, exitError, run(context.Background(), []string{"history", "append", "--history", bad, snap}, strings.NewReader(""), &stdout, &stderr))
	assert.Contains(t, stderr.String(), "must not be negative")
	after, err := os.ReadFile(bad)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "an invalid history is never overwritten")
}

// TestCommandUsageErrors covers the usage paths of the offline commands: each exits 2 and says
// what is missing, and none writes a file.
func TestCommandUsageErrors(t *testing.T) {
	dir := t.TempDir()
	snap := writeFile(t, dir, "s.json", `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-12-01T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 1, "read_bytes": 1, "write_bytes": 1}]}`)
	v1 := writeFile(t, dir, "v1.json", `{"schema_version": "1.0", "network": "testnet", "generated_at": "2026-12-01T00:00:00Z", "functions": [{"name": "g", "cpu_instructions": 1, "read_bytes": 1, "write_bytes": 1, "memory_bytes": 1}]}`)
	empty := writeFile(t, dir, "empty-history.json", `{"snapshots": []}`)
	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{"validate without files", []string{"validate"}, "validate needs at least one snapshot file."},
		{"validate unknown flag", []string{"validate", "--nope", snap}, "Usage: budget-core validate"},
		{"merge one file", []string{"merge", snap, "--output", filepath.Join(dir, "m.json")}, "merge needs at least two snapshot files."},
		{"merge without output", []string{"merge", snap, v1}, "--output is required."},
		{"merge unknown flag", []string{"merge", "--nope"}, "Usage: budget-core merge"},
		{"merge schema mismatch", []string{"merge", snap, v1, "--output", filepath.Join(dir, "m.json")}, "different schema versions"},
		{"merge missing file", []string{"merge", snap, filepath.Join(dir, "missing.json"), "--output", filepath.Join(dir, "m.json")}, "missing.json"},
		{"history without subcommand", []string{"history"}, "Usage: budget-core history <append|report>"},
		{"history unknown subcommand", []string{"history", "prune"}, `Unknown history command "prune".`},
		{"append without history", []string{"history", "append", snap}, "Usage: budget-core history append"},
		{"append unknown flag", []string{"history", "append", "--nope"}, "Usage: budget-core history append"},
		{"report without file", []string{"history", "report"}, "Usage: budget-core history report"},
		{"report unknown flag", []string{"history", "report", "--nope", empty}, "Usage: budget-core history report"},
		{"report empty history", []string{"history", "report", empty}, "history has no snapshots."},
		{"report missing history", []string{"history", "report", filepath.Join(dir, "nope.json")}, "history has no snapshots."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, got, "stderr: %s", stderr.String())
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
	_, err := os.Stat(filepath.Join(dir, "m.json"))
	assert.True(t, os.IsNotExist(err), "no merged file is written after an error")
}

func TestLatestGeneratedAtAndDisplayTime(t *testing.T) {
	snaps := []*Snapshot{{GeneratedAt: ""}, {GeneratedAt: "2026-12-02T00:00:00Z"}, {GeneratedAt: "2026-12-01T00:00:00Z"}}
	assert.Equal(t, "2026-12-02T00:00:00Z", latestGeneratedAt(snaps))
	assert.Equal(t, "not a time", latestGeneratedAt([]*Snapshot{{GeneratedAt: "not a time"}}))
	assert.Equal(t, "", latestGeneratedAt([]*Snapshot{{GeneratedAt: ""}}))
	assert.Equal(t, "unknown", displayTime(""))
	assert.Equal(t, "not a time", displayTime("not a time"))
	assert.Equal(t, "2026-12-02", displayTime("2026-12-02T10:00:00Z"))
}

func TestHistoryReportGapsAndChanges(t *testing.T) {
	dir := t.TempDir()
	hist := writeFile(t, dir, "h.json", `{"snapshots": [
		{"schema_version": "2.0", "network": "testnet", "commit_sha": "aaa", "generated_at": "2026-12-01T00:00:00Z", "functions": [
			{"name": "f", "cpu_instructions": 100, "read_bytes": 0, "write_bytes": 10, "read_entries": 2},
			{"name": "gone", "cpu_instructions": 5, "read_bytes": 1, "write_bytes": 1}]},
		{"schema_version": "2.0", "network": "testnet", "commit_sha": "bbb", "generated_at": "2026-12-02T00:00:00Z", "functions": [
			{"name": "f", "cpu_instructions": 150, "read_bytes": 4, "write_bytes": 10, "write_entries": 1},
			{"name": "new", "cpu_instructions": 7, "read_bytes": 1, "write_bytes": 1}]}]}`)
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "report", hist}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	out := stdout.String()
	for _, want := range []string{
		"| f | CPUInstructions | 100 | 150 | +50 (+50.00%) |",
		"| f | ReadBytes | 0 | 4 | +4 (from 0) |",
		"| f | WriteBytes | 10 | 10 | 0 (0.00%) |",
		"| f | ReadEntries | 2 | n/a | n/a | latest value missing |",
		"| f | WriteEntries | n/a | 1 | n/a | first value missing |",
		"| gone | CPUInstructions | 5 | n/a | n/a | missing in latest snapshot |",
		"| gone | ReadEntries | n/a | n/a | n/a | missing in latest snapshot; first value missing |",
		"| new | CPUInstructions | n/a | 7 | n/a | added after first snapshot |",
		"| new | WriteEntries | n/a | n/a | n/a | added after first snapshot; latest value missing |",
	} {
		assert.Contains(t, out, want)
	}
	stdout.Reset()
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "report", hist, "--since", "2026-12-02"}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "History report: 1 snapshots")
	stdout.Reset()
	require.Equal(t, exitOK, run(context.Background(), []string{"history", "report", hist, "--since", "2026-12-01T12:00:00Z"}, strings.NewReader(""), &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "History report: 1 snapshots")
}
