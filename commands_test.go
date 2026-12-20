package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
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

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestShowSnapshotTable(t *testing.T) {
	code, out, errOut := runCLI(t, "show", "testdata/snapshot_testnet.json")
	require.Equal(t, exitOK, code, errOut)
	assert.Empty(t, errOut)
	for _, want := range []string{
		"Schema: 2.0",
		"Network: testnet",
		"Generated at: 2026-10-26T23:21:33Z",
		"Commit: not reported",
		"Functions: 2",
		"| Function | CPU Instructions | Memory (bytes) | Read Bytes | Write Bytes | Read Entries | Write Entries | % of Network Cap |",
		"| balance_check | 91406 | not reported | 144 | 0 | 2 | 0 | 0.50% |",
		"| transfer_to_contract | 218663 | not reported | 144 | 368 | 3 | 2 | 1.00% |",
	} {
		assert.Contains(t, out, want)
	}
}

func TestShowUnknownAndOldCapValues(t *testing.T) {
	snap := `{
  "schema_version": "1.0",
  "network": "testnet",
  "generated_at": "",
  "commit_sha": "",
  "functions": [
    {"name": "old", "cpu_instructions": 10, "memory_bytes": 99, "read_bytes": 1, "write_bytes": 2, "pct_of_network_cap": 0},
    {"name": "a|b<c>", "cpu_instructions": 20, "memory_bytes": null, "read_bytes": 1, "write_bytes": 2, "read_entries": null, "write_entries": null, "pct_of_network_cap": 0.25}
  ]
}`
	file := writeTemp(t, "old.json", snap)
	code, out, errOut := runCLI(t, "show", file)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "Generated at: not reported")
	assert.Contains(t, out, "| old | 10 | 99 | 1 | 2 | not reported | not reported | not recorded |")
	assert.Contains(t, out, `| a\|b&lt;c&gt; | 20 | not reported | 1 | 2 | not reported | not reported | 0.25% |`, "names are escaped as in the report")
}

func TestShowSort(t *testing.T) {
	snap := `{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","functions":[
		{"name":"beta","cpu_instructions":30,"memory_bytes":null,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0,"pct_of_network_cap":1},
		{"name":"alpha","cpu_instructions":10,"memory_bytes":5,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0,"pct_of_network_cap":1},
		{"name":"gamma","cpu_instructions":20,"memory_bytes":null,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0,"pct_of_network_cap":1}
	]}`
	file := writeTemp(t, "s.json", snap)
	rows := func(args ...string) []string {
		code, out, errOut := runCLI(t, append([]string{"show", file}, args...)...)
		require.Equal(t, exitOK, code, errOut)
		var names []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| Function") && !strings.HasPrefix(line, "|---") {
				names = append(names, strings.TrimSpace(strings.Split(line, "|")[1]))
			}
		}
		return names
	}
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows(), "default sorts by name")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows("--sort", "name"))
	assert.Equal(t, []string{"beta", "gamma", "alpha"}, rows("--sort", "cpu_instructions"), "metrics sort highest first")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows("--sort=memory_bytes"), "missing metrics sort last")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows("--sort", "memory_bytes"))
}

func TestShowUsageErrors(t *testing.T) {
	for _, tc := range []struct{ args []string }{
		{[]string{"show"}},
		{[]string{"show", "testdata/snapshot_testnet.json", "extra.json"}},
		{[]string{"show", "testdata/snapshot_testnet.json", "--sort", "nope"}},
		{[]string{"show", "testdata/snapshot_testnet.json", "--bogus"}},
	} {
		code, out, errOut := runCLI(t, tc.args...)
		assert.Equal(t, exitError, code)
		assert.Empty(t, out)
		assert.NotEmpty(t, errOut)
	}
	code, _, errOut := runCLI(t, "show", "no-such-file.json")
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "Error reading snapshot")
}

func TestMigrateOldSnapshot(t *testing.T) {
	old := `{"schema_version":"1.0","network":"testnet","generated_at":"2025-01-01T00:00:00Z","commit_sha":"abc","functions":[
		{"name":"f","cpu_instructions":1000,"memory_bytes":12,"read_bytes":1,"write_bytes":2,"pct_of_network_cap":0}
	]}`
	in := writeTemp(t, "old.json", old)
	outPath := filepath.Join(t.TempDir(), "new.json")
	code, _, errOut := runCLI(t, "migrate", in, "--output", outPath)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "cpu_instructions in 1.0 snapshots include the RPC's simulation padding")
	assert.Contains(t, errOut, "not comparable")
	assert.Contains(t, errOut, "nothing is estimated")

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var s Snapshot
	require.NoError(t, json.Unmarshal(data, &s))
	assert.Equal(t, "2.0", s.SchemaVersion)
	require.Len(t, s.Functions, 1)
	assert.Equal(t, int64(1000), s.Functions[0].CPUInstructions, "CPU kept as recorded, not guessed")
	assert.NotNil(t, s.Functions[0].MemoryBytes)
	assert.Nil(t, s.Functions[0].ReadEntries, "missing entry counts stay unknown")
	assert.Nil(t, s.Functions[0].WriteEntries)
	assert.Contains(t, string(data), `"read_entries": null`)
	assert.Contains(t, string(data), `"write_entries": null`)
}

func TestMigrateCurrentSnapshotCopiedUnchanged(t *testing.T) {
	cur := "{\"schema_version\":\"2.0\",\"network\":\"testnet\",\"generated_at\":\"2026-01-01T00:00:00Z\",\"commit_sha\":\"\",\"functions\":[]}\n"
	in := writeTemp(t, "cur.json", cur)
	outPath := filepath.Join(t.TempDir(), "out.json")
	code, _, errOut := runCLI(t, "migrate", in, "--output", outPath)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Already current")
	got, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, cur, string(got))
}

func TestMigrateHistoryFile(t *testing.T) {
	hist := `{
  "snapshots": [
    {"schema_version": "1.0", "network": "testnet", "generated_at": "2025-01-01T00:00:00Z", "commit_sha": "", "functions": [{"name": "a", "cpu_instructions": 5, "memory_bytes": 1, "read_bytes": 0, "write_bytes": 0}]},
    {"schema_version": "2.0", "network": "testnet", "generated_at": "2026-01-01T00:00:00Z", "commit_sha": "", "functions": []}
  ]
}`
	in := writeTemp(t, "history.json", hist)
	outPath := filepath.Join(t.TempDir(), "history-out.json")
	code, _, errOut := runCLI(t, "migrate", in, "--output", outPath)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Migrated 1 of 2 snapshots; 1 were already current")
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var parsed struct {
		Snapshots []Snapshot `json:"snapshots"`
	}
	require.NoError(t, json.Unmarshal(data, &parsed))
	require.Len(t, parsed.Snapshots, 2)
	assert.Equal(t, "2.0", parsed.Snapshots[0].SchemaVersion)
	assert.Nil(t, parsed.Snapshots[0].Functions[0].ReadEntries)
	assert.Equal(t, "2.0", parsed.Snapshots[1].SchemaVersion)
}

func TestMigrateErrors(t *testing.T) {
	bad := writeTemp(t, "v3.json", `{"schema_version":"3.0","functions":[]}`)
	outPath := filepath.Join(t.TempDir(), "out.json")
	code, out, errOut := runCLI(t, "migrate", bad, "--output", outPath)
	assert.Equal(t, exitError, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "unsupported snapshot schema_version")
	code, _, _ = runCLI(t, "migrate", bad)
	assert.Equal(t, exitError, code, "--output is required")
	assert.NoFileExists(t, outPath)
}

func TestInspectCommittedFixtures(t *testing.T) {
	code, out, errOut := runCLI(t, "inspect", "testdata/fixture.json")
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "Entry 1: balance_check")
	assert.Contains(t, out, "source: GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	assert.Contains(t, out, "contract: CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC")
	assert.Contains(t, out, "function: balance")
	assert.Contains(t, out, "auth entries: 0")
	assert.Contains(t, out, "Entry 2: transfer_to_contract")
	assert.Contains(t, out, "args: [GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ, CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC, 10000000]")
	assert.Contains(t, out, "auth entries: 1")

	code, out, errOut = runCLI(t, "inspect", "testdata/counter/fixture_v1.json")
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "function: bump")
}

func TestInspectBadEntryContinuesAndExitsTwo(t *testing.T) {
	bad := `[
		{"name": "broken", "fixture_id": "b", "xdr": "AAAA"},
		{"name": "good", "fixture_id": "g", "xdr": "AAAAAgAAAAB6WJBvRbhByu1v17qJ+EEGk2YGFdQ4ZMaO1IWybkY6rwAAAGQAUmjIAAAAPAAAAAAAAAAAAAAAAQAAAAAAAAAYAAAAAAAAAAH3fZJdSv75UNcYWSIncRzYnbELIgD+/P5WJkiQnhQAawAAAARidW1wAAAAAAAAAAAAAAAAAAAAAA=="}
	]`
	file := writeTemp(t, "bad.json", bad)
	code, out, errOut := runCLI(t, "inspect", file)
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "")
	assert.Contains(t, out, "Entry 1: broken")
	assert.Contains(t, out, "error:")
	assert.Contains(t, out, "Entry 2: good")
	assert.Contains(t, out, "function: bump")
}

func TestReadableScValTypes(t *testing.T) {
	b := true
	i32 := xdr.Int32(-7)
	v := scVec(scSym("a"), xdr.ScVal{Type: xdr.ScValTypeScvBool, B: &b}, xdr.ScVal{Type: xdr.ScValTypeScvI32, I32: &i32})
	assert.Equal(t, "[a, true, -7]", readableScVal(v))

	str := xdr.ScString("v\n")
	m := scMap(scSym("k"), xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &str})
	assert.Equal(t, `{k: "v\n"}`, readableScVal(m))
	assert.Equal(t, "10000000", readableScVal(xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: 0, Lo: 10000000}}))
	assert.Equal(t, "-1", readableScVal(xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: -1, Lo: ^xdr.Uint64(0)}}))
	raw := xdr.ScBytes{10, 11}
	assert.Equal(t, "0x0a0b", readableScVal(xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &raw}))
}

func TestReadableScValMoreTypes(t *testing.T) {
	i64 := xdr.Int64(-9)
	u32 := xdr.Uint32(7)
	u64 := xdr.Uint64(18446744073709551615)
	tp := xdr.TimePoint(1700000000)
	dur := xdr.Duration(60)
	empty := &xdr.ScVec{}
	var nilVec *xdr.ScVec
	contract := xdr.ContractId{1}
	addr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract}
	tests := []struct {
		name string
		v    xdr.ScVal
		want string
	}{
		{"void", xdr.ScVal{Type: xdr.ScValTypeScvVoid}, "void"},
		{"i64", xdr.ScVal{Type: xdr.ScValTypeScvI64, I64: &i64}, "-9"},
		{"u32", xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u32}, "7"},
		{"u64", xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: &u64}, "18446744073709551615"},
		{"u128 high half", xdr.ScVal{Type: xdr.ScValTypeScvU128, U128: &xdr.UInt128Parts{Hi: 1, Lo: 0}}, "18446744073709551616"},
		{"u256 low limb", xdr.ScVal{Type: xdr.ScValTypeScvU256, U256: &xdr.UInt256Parts{LoLo: 5}}, "5"},
		{"u256 second limb", xdr.ScVal{Type: xdr.ScValTypeScvU256, U256: &xdr.UInt256Parts{LoHi: 1}}, "18446744073709551616"},
		{"i256 minus one", xdr.ScVal{Type: xdr.ScValTypeScvI256, I256: &xdr.Int256Parts{HiHi: -1, HiLo: ^xdr.Uint64(0), LoHi: ^xdr.Uint64(0), LoLo: ^xdr.Uint64(0)}}, "-1"},
		{"i256 positive", xdr.ScVal{Type: xdr.ScValTypeScvI256, I256: &xdr.Int256Parts{LoLo: 42}}, "42"},
		{"timepoint", xdr.ScVal{Type: xdr.ScValTypeScvTimepoint, Timepoint: &tp}, "1700000000"},
		{"duration", xdr.ScVal{Type: xdr.ScValTypeScvDuration, Duration: &dur}, "60"},
		{"empty vec", xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &empty}, "[]"},
		{"nil vec", xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &nilVec}, "[]"},
		{"address", xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &addr}, scAddressText(addr)},
		{"address missing", xdr.ScVal{Type: xdr.ScValTypeScvAddress}, "address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, readableScVal(tt.v))
		})
	}
	assert.Equal(t, "0", i256Text(nil))
	assert.Equal(t, "0", i256UnsignedText(nil))
}

func TestShowSortEveryMetric(t *testing.T) {
	snap := `{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","functions":[
		{"name":"a","cpu_instructions":1,"read_bytes":3,"write_bytes":1,"read_entries":null,"write_entries":2,"pct_of_network_cap":0.5},
		{"name":"b","cpu_instructions":2,"read_bytes":1,"write_bytes":3,"read_entries":4,"write_entries":null,"pct_of_network_cap":1.5},
		{"name":"c","cpu_instructions":3,"read_bytes":2,"write_bytes":2,"read_entries":5,"write_entries":1,"pct_of_network_cap":1.5}
	]}`
	file := writeTemp(t, "metrics.json", snap)
	rows := func(key string) []string {
		code, out, errOut := runCLI(t, "show", file, "--sort", key)
		require.Equal(t, exitOK, code, errOut)
		var names []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| Function") {
				names = append(names, strings.TrimSpace(strings.Split(line, "|")[1]))
			}
		}
		return names
	}
	assert.Equal(t, []string{"a", "c", "b"}, rows("read_bytes"))
	assert.Equal(t, []string{"b", "c", "a"}, rows("write_bytes"))
	assert.Equal(t, []string{"c", "b", "a"}, rows("read_entries"))
	assert.Equal(t, []string{"a", "c", "b"}, rows("write_entries"))
	assert.Equal(t, []string{"b", "c", "a"}, rows("pct_of_network_cap"), "ties sort by name")

	code, out, _ := runCLI(t, "show", "--help")
	assert.Equal(t, exitOK, code)
	assert.Contains(t, out, "Sort keys:")
	code, _, errOut := runCLI(t, "show", file, "--sort")
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "--sort needs a value.")
	code, _, errOut = runCLI(t, "show", filepath.Join(t.TempDir(), "missing.json"))
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "Error reading snapshot")
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitOK, run(context.Background(), []string{"show", "-"}, strings.NewReader(snap), &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "Functions: 3")
}

func TestMigrateAndInspectUsage(t *testing.T) {
	dir := t.TempDir()
	old := writeTemp(t, "old.json", `{"schema_version":"1.0","network":"testnet","functions":[{"name":"f","cpu_instructions":1,"memory_bytes":2,"read_bytes":3,"write_bytes":4}]}`)
	tests := []struct {
		name       string
		args       []string
		stdin      string
		want       int
		wantStdout string
		wantStderr string
	}{
		{name: "migrate help", args: []string{"migrate", "--help"}, want: exitOK, wantStdout: "Usage: budget-core migrate"},
		{name: "migrate --output without a value", args: []string{"migrate", old, "--output"}, want: exitError, wantStderr: "--output needs a value."},
		{name: "migrate unknown option", args: []string{"migrate", old, "--nope"}, want: exitError, wantStderr: "Unknown option --nope."},
		{name: "migrate missing file", args: []string{"migrate", filepath.Join(dir, "nope.json"), "--output", "-"}, want: exitError, wantStderr: "Error reading"},
		{name: "migrate empty input", args: []string{"migrate", "-", "--output", "-"}, stdin: "  ", want: exitError, wantStderr: "input is empty"},
		{name: "migrate a fixture array", args: []string{"migrate", "-", "--output", "-"}, stdin: "[]", want: exitError, wantStderr: `expected a snapshot or a history file`},
		{name: "migrate bad JSON", args: []string{"migrate", "-", "--output", "-"}, stdin: "{", want: exitError, wantStderr: "Error reading -"},
		{name: "migrate snapshots not an array", args: []string{"migrate", "-", "--output", "-"}, stdin: `{"snapshots": 3}`, want: exitError, wantStderr: `"snapshots" must be an array`},
		{name: "migrate unknown schema", args: []string{"migrate", "-", "--output", "-"}, stdin: `{"schema_version": "9.0", "functions": []}`, want: exitError, wantStderr: "9.0"},
		{name: "migrate equals form to stdout", args: []string{"migrate", old, "--output=-"}, want: exitOK, wantStdout: `"schema_version": "2.0"`, wantStderr: "Warning: migrated from schema 1.0 to 2.0."},
		{name: "migrate -o form", args: []string{"migrate", old, "-o", filepath.Join(dir, "o.json")}, want: exitOK, wantStderr: "Wrote "},
		{name: "migrate -o= form", args: []string{"migrate", old, "-o=" + filepath.Join(dir, "o2.json")}, want: exitOK, wantStderr: "Wrote "},
		{name: "migrate to a folder", args: []string{"migrate", old, "--output", dir}, want: exitError, wantStderr: "Error writing"},
		{name: "inspect help", args: []string{"inspect", "--help"}, want: exitOK, wantStdout: "Usage: budget-core inspect"},
		{name: "inspect unknown option", args: []string{"inspect", "--nope"}, want: exitError, wantStderr: "Unknown option --nope."},
		{name: "inspect without a file", args: []string{"inspect"}, want: exitError, wantStderr: "Usage: budget-core inspect"},
		{name: "inspect missing file", args: []string{"inspect", filepath.Join(dir, "nope.json")}, want: exitError, wantStderr: "Error opening fixture"},
		{name: "inspect bad JSON", args: []string{"inspect", "-"}, stdin: "{", want: exitError, wantStderr: "Error decoding fixture JSON"},
		{name: "inspect empty xdr", args: []string{"inspect", "-"}, stdin: `[{"name": "f", "xdr": " "}]`, want: exitError, wantStdout: "error: entry has no xdr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(tt.stdin), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}

func TestMigrateHistoryKeepsOtherKeys(t *testing.T) {
	history := `{"note": "kept", "snapshots": [
		{"schema_version": "1.0", "network": "testnet", "functions": [{"name": "f", "cpu_instructions": 1, "memory_bytes": 2, "read_bytes": 3, "write_bytes": 4}]},
		{"schema_version": "2.0", "network": "testnet", "functions": []}]}`
	var stdout, stderr bytes.Buffer
	require.Equal(t, exitOK, run(context.Background(), []string{"migrate", "-", "--output", "-"}, strings.NewReader(history), &stdout, &stderr), stderr.String())
	var out struct {
		Note      string     `json:"note"`
		Snapshots []Snapshot `json:"snapshots"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &out), stdout.String())
	assert.Equal(t, "kept", out.Note)
	require.Len(t, out.Snapshots, 2)
	assert.Equal(t, "2.0", out.Snapshots[0].SchemaVersion)
	assert.Nil(t, out.Snapshots[0].Functions[0].ReadEntries)
	assert.Contains(t, stderr.String(), "Migrated 1 of 2 snapshots; 1 were already current.")

	stdout.Reset()
	stderr.Reset()
	bad := `{"snapshots": [{"schema_version": "2.0", "functions": []}, {"schema_version": "7.0", "functions": []}]}`
	assert.Equal(t, exitError, run(context.Background(), []string{"migrate", "-", "--output", "-"}, strings.NewReader(bad), &stdout, &stderr))
	assert.Contains(t, stderr.String(), "snapshot 2:")
	assert.Empty(t, stdout.String())
}
