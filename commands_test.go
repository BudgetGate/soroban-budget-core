package main

import (
	"bytes"
	"os"
	"path/filepath"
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
		{name: "invalid json", args: []string{"validate", badJSON}, want: exitError, wantStdout: []string{"invalid\t" + badJSON, "invalid JSON"}},
		{name: "multiple files", args: []string{"validate", valid, badSchema}, want: exitError, wantStdout: []string{"ok\t" + valid, "invalid\t" + badSchema}},
		{name: "missing arg", args: []string{"validate"}, want: exitError, wantStderr: []string{"validate needs at least one snapshot file"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(tt.args, &stdout, &stderr)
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
	code := run([]string{"merge", a, b, "--output", out}, &stdout, &stderr)
	require.Equal(t, exitOK, code, "stderr=%s", stderr.String())
	assert.Contains(t, stdout.String(), "merged 2 snapshots (2 functions)")

	merged, code := readSnapshot("merged", out, &stderr)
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
		code := run([]string{"merge", a, b, "--output", filepath.Join(dir, "out.json")}, &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "duplicate function names")
	})

	t.Run("prefix makes names unique", func(t *testing.T) {
		out := filepath.Join(dir, "pref.json")
		var stdout, stderr bytes.Buffer
		code := run([]string{"merge", a, b, "--output", out, "--prefix"}, &stdout, &stderr)
		require.Equal(t, exitOK, code, "stderr=%s", stderr.String())
		merged, c := readSnapshot("merged", out, &stderr)
		require.Equal(t, exitOK, c)
		require.Len(t, merged.Functions, 2)
		assert.Equal(t, "a.f", merged.Functions[0].Name)
		assert.Equal(t, "b.f", merged.Functions[1].Name)
	})

	t.Run("network mismatch", func(t *testing.T) {
		b2 := filepath.Join(dir, "b2.json")
		require.NoError(t, os.WriteFile(b2, []byte(`{"schema_version":"2.0","network":"mainnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"abc","functions":[{"name":"g","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`), 0o644))
		var stdout, stderr bytes.Buffer
		code := run([]string{"merge", a, b2, "--output", filepath.Join(dir, "o2.json")}, &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "different networks")
	})

	t.Run("commit mismatch", func(t *testing.T) {
		b2 := filepath.Join(dir, "b3.json")
		require.NoError(t, os.WriteFile(b2, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"def","functions":[{"name":"g","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]}`), 0o644))
		var stdout, stderr bytes.Buffer
		code := run([]string{"merge", a, b2, "--output", filepath.Join(dir, "o3.json")}, &stdout, &stderr)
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
	require.Equal(t, exitOK, run([]string{"history", "append", "--history", hist, s1}, &stdout, &stderr), stderr.String())
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run([]string{"history", "append", "--history", hist, s2}, &stdout, &stderr), stderr.String())
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run([]string{"history", "append", "--history", hist, s3}, &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "3 snapshots")

	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run([]string{"history", "report", hist}, &stdout, &stderr), stderr.String())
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
	require.Equal(t, exitOK, run([]string{"history", "append", "--history", hist, s, "--limit", "1"}, &stdout, &stderr), stderr.String())
	stdout.Reset()
	stderr.Reset()
	require.Equal(t, exitOK, run([]string{"history", "append", "--history", hist, s, "--limit", "1"}, &stdout, &stderr), stderr.String())

	h, err := readHistoryFile(hist)
	require.NoError(t, err)
	assert.Len(t, h.Snapshots, 1)

	// invalid existing history is not overwritten
	bad := filepath.Join(dir, "bad.json")
	require.NoError(t, os.WriteFile(bad, []byte("{"), 0o644))
	stdout.Reset()
	stderr.Reset()
	code := run([]string{"history", "append", "--history", bad, s}, &stdout, &stderr)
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
	require.Equal(t, exitOK, run([]string{"history", "report", hist, "--since", "c2"}, &stdout, &stderr), stderr.String())
	assert.Contains(t, stdout.String(), "History report: 1 snapshots")
	assert.Contains(t, stdout.String(), "| f | CPUInstructions | 2 | 2 | 0 (0.00%) |  |")

	stdout.Reset()
	stderr.Reset()
	code := run([]string{"history", "report", hist, "--since", "nope"}, &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr.String(), "No snapshot found matching --since")

	badNet := filepath.Join(dir, "badnet.json")
	require.NoError(t, os.WriteFile(badNet, []byte(`{"snapshots":[
{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","commit_sha":"c1","functions":[{"name":"f","cpu_instructions":1,"read_bytes":0,"write_bytes":0}]},
{"schema_version":"2.0","network":"mainnet","generated_at":"2026-02-01T00:00:00Z","commit_sha":"c2","functions":[{"name":"f","cpu_instructions":2,"read_bytes":0,"write_bytes":0}]}
]}`), 0o644))
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"history", "report", badNet}, &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr.String(), "multiple networks")
}
