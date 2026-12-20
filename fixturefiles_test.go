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

func TestRunSeveralFixtureFiles(t *testing.T) {
	dir := t.TempDir()
	xdr := validFixtureXDR(t)
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	entry := func(name string) string {
		return `{"name": "` + name + `", "fixture_id": "` + name + `", "xdr": "` + xdr + `"}`
	}
	base := write("base.json", `{"schema_version": "2.0", "functions": []}`)
	improvedBase := write("improved-base.json", `{"schema_version": "2.0", "functions": [{"name": "a", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 52, "read_entries": 0, "write_entries": 0}, {"name": "b", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 52, "read_entries": 0, "write_entries": 0}]}`)
	fb := write("fx/b.json", `[`+entry("b")+`]`)
	fa := write("fx/a.json", `[`+entry("a")+`]`)
	dupA := write("dup/a.json", `[`+entry("a")+`]`)
	inFile := write("dup/in-file.json", `[`+entry("c")+`, `+entry("c")+`]`)
	bad := write("bad.json", `[`)
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	tests := []struct {
		name       string
		args       []string
		stdin      string
		want       int
		wantOrder  []string
		wantStdout string
		wantStderr string
	}{
		{name: "flags keep their order", args: []string{"--baseline", base, "--fixture", fb, "--fixture", fa}, want: exitOK, wantOrder: []string{"| b | CPUInstructions |", "| a | CPUInstructions |"}},
		{name: "a glob is read in sorted order", args: []string{"--baseline", base, "--fixture", filepath.Join(dir, "fx", "*.json")}, want: exitOK, wantOrder: []string{"| a | CPUInstructions |", "| b | CPUInstructions |"}},
		{name: "a file named twice is read once", args: []string{"--baseline", base, "--fixture", fa, "--fixture", filepath.Join(dir, "fx", "*.json")}, want: exitOK, wantOrder: []string{"| a | CPUInstructions |", "| b | CPUInstructions |"}},
		{name: "standard input with a file", args: []string{"--baseline", base, "--fixture", "-", "--fixture", fb}, stdin: `[` + entry("a") + `]`, want: exitOK, wantOrder: []string{"| a | CPUInstructions |", "| b | CPUInstructions |"}},
		{name: "a name in two files names both", args: []string{"--baseline", base, "--fixture", fa, "--fixture", dupA}, want: exitError, wantStderr: `Fixture entry "a" is in both ` + fa + ` and ` + dupA},
		{name: "a repeat inside one file keeps its message", args: []string{"--baseline", base, "--fixture", fa, "--fixture", inFile}, want: exitError, wantStderr: `Fixture has more than one entry named "c"`},
		{name: "a glob that matches nothing", args: []string{"--baseline", base, "--fixture", filepath.Join(dir, "nope-*.json")}, want: exitError, wantStderr: "matched no files."},
		{name: "a bad glob", args: []string{"--baseline", base, "--fixture", filepath.Join(dir, "[")}, want: exitError, wantStderr: "is not valid"},
		{name: "bad JSON names the file", args: []string{"--baseline", base, "--fixture", fa, "--fixture", bad}, want: exitError, wantStderr: "Error decoding fixture JSON in " + bad},
		{name: "standard input twice", args: []string{"--baseline", base, "--fixture", "-", "--fixture", "-"}, want: exitError, wantStderr: "Standard input can be used with - only once"},
		{name: "the update hint lists every file", args: []string{"--baseline", improvedBase, "--fixture", fa, "--fixture", fb}, want: exitOK, wantStdout: "--fixture " + fa + " --fixture " + fb + " --output-json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append(tt.args, "--rpc-url", rpc.URL, "--cap-warning-pct", "0")
			got := run(context.Background(), args, strings.NewReader(tt.stdin), &stdout, &stderr)
			require.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			out := stdout.String()
			last := -1
			for _, row := range tt.wantOrder {
				i := strings.Index(out, row)
				require.GreaterOrEqual(t, i, 0, "missing %q in %s", row, out)
				assert.Greater(t, i, last, "%q out of order", row)
				last = i
			}
			assert.Contains(t, out, tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.want == exitError {
				assert.Empty(t, out)
			}
		})
	}
}

func TestDryRunSeveralFixtureFiles(t *testing.T) {
	dir := t.TempDir()
	xdr := validFixtureXDR(t)
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version": "2.0", "functions": []}`), 0o644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "fx"), 0o755))
	for _, n := range []string{"a", "b"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "fx", n+".json"), []byte(`[{"name": "`+n+`", "fixture_id": "`+n+`", "xdr": "`+xdr+`"}]`), 0o644))
	}
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()
	var stdout, stderr bytes.Buffer
	got := run(context.Background(), []string{"--dry-run", "--baseline", base, "--fixture", filepath.Join(dir, "fx", "*.json"), "--rpc-url", rpc.URL, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	assert.Contains(t, stdout.String(), `- Calls: 2 ("a", "b")`)
}

func TestFixtureHintArg(t *testing.T) {
	assert.Equal(t, "", fixtureHintArg(nil))
	assert.Equal(t, "a.json", fixtureHintArg([]string{"a.json"}))
	assert.Equal(t, "a.json --fixture b.json", fixtureHintArg([]string{"a.json", "b.json"}))
	assert.Equal(t, "-", fixtureHintArg([]string{"a.json", "-"}))
}
