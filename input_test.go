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

// TestStdinInputs covers reading snapshots and fixtures from standard input, the byte order mark
// PowerShell may add, the size limit and --output-json -.
func TestStdinInputs(t *testing.T) {
	dir := t.TempDir()
	snapshot := `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`
	empty := `{"schema_version": "2.0", "functions": []}`
	base := writeFile(t, dir, "base.json", snapshot)
	emptyPath := writeFile(t, dir, "empty.json", empty)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`)
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	tests := []struct {
		name       string
		args       []string
		stdin      string
		want       int
		wantStdout string
		wantStderr string
		emptyOut   bool
	}{
		{
			name:       "baseline from standard input",
			args:       []string{"--baseline", "-", "--new", base, "--rpc-url", rpc.URL},
			stdin:      snapshot,
			want:       exitOK,
			wantStdout: "| f | CPUInstructions | 1000 | 1000 |",
		},
		{
			name:       "new snapshot from standard input",
			args:       []string{"--baseline", base, "--new", "-", "--rpc-url", rpc.URL},
			stdin:      snapshot,
			want:       exitOK,
			wantStdout: "| f | CPUInstructions | 1000 | 1000 |",
		},
		{
			name:       "fixture from standard input",
			args:       []string{"--baseline", emptyPath, "--fixture", "-", "--rpc-url", rpc.URL},
			stdin:      `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`,
			want:       exitOK,
			wantStdout: "| f | CPUInstructions | n/a | 1000 |",
		},
		{
			name:       "byte order mark is handled",
			args:       []string{"--baseline", "-", "--new", base, "--rpc-url", rpc.URL},
			stdin:      "\xef\xbb\xbf" + snapshot,
			want:       exitOK,
			wantStdout: "| f | CPUInstructions | 1000 | 1000 |",
		},
		{
			name:       "byte order mark in a fixture is handled",
			args:       []string{"--baseline", emptyPath, "--fixture", "-", "--rpc-url", rpc.URL},
			stdin:      "\xef\xbb\xbf" + `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`,
			want:       exitOK,
			wantStdout: "| f | CPUInstructions | n/a | 1000 |",
		},
		{
			name:       "empty standard input",
			args:       []string{"--baseline", "-", "--new", base, "--rpc-url", rpc.URL},
			stdin:      "",
			want:       exitError,
			wantStderr: "Error reading baseline from standard input: input is empty",
			emptyOut:   true,
		},
		{
			name:       "empty fixture on standard input",
			args:       []string{"--baseline", emptyPath, "--fixture", "-", "--rpc-url", rpc.URL},
			stdin:      "  \n",
			want:       exitError,
			wantStderr: "Error reading fixture from standard input: input is empty",
			emptyOut:   true,
		},
		{
			name:       "standard input used twice",
			args:       []string{"--baseline", "-", "--new", "-", "--rpc-url", rpc.URL},
			stdin:      snapshot,
			want:       exitError,
			wantStderr: "Standard input can be used with - only once",
			emptyOut:   true,
		},
		{
			name:       "invalid snapshot on standard input",
			args:       []string{"--baseline", "-", "--new", base, "--rpc-url", rpc.URL},
			stdin:      "{bad",
			want:       exitError,
			wantStderr: "Error reading baseline from standard input:",
			emptyOut:   true,
		},
		{
			name:       "output-json to standard output moves the report to stderr",
			args:       []string{"--baseline", base, "--new", base, "--cap-warning-pct", "0", "--output-json", "-"},
			want:       exitOK,
			wantStderr: "Writing the snapshot to standard output; the report goes to standard error.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(tt.stdin), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.emptyOut {
				assert.Empty(t, stdout.String())
			}
			if contains(tt.args, "--output-json") && contains(tt.args, "-") {
				assert.Contains(t, stderr.String(), "| Function | Metric |")
				s, err := ParseSnapshot(strings.NewReader(stdout.String()))
				require.NoError(t, err, "stdout is the snapshot JSON: %s", stdout.String())
				require.Len(t, s.Functions, 1)
				assert.Equal(t, int64(1000), s.Functions[0].CPUInstructions)
			}
		})
	}

	t.Run("standard input has a size limit", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		big := strings.NewReader(strings.Repeat(" ", maxInputBytes+1))
		got := run(context.Background(), []string{"--baseline", "-", "--new", base}, big, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), "larger than")
		assert.Empty(t, stdout.String())
	})

	t.Run("fixture file and snapshot file still work", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run(context.Background(), []string{"--baseline", emptyPath, "--fixture", fixture, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, got, stderr.String())
		assert.Contains(t, stdout.String(), "| f | CPUInstructions | n/a | 1000 |")
	})

	t.Run("regular file is not a terminal", func(t *testing.T) {
		f, err := os.Create(filepath.Join(dir, "in.txt"))
		require.NoError(t, err)
		defer f.Close()
		assert.False(t, isTerminal(f))
		assert.False(t, isTerminal(strings.NewReader("")))
	})
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
