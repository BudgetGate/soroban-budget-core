package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunReferenceBaseline(t *testing.T) {
	dir := t.TempDir()
	snap := func(name, network, extra string, cpu int) string {
		return writeFile(t, dir, name, `{"schema_version": "2.0", "network": "`+network+`", `+extra+`"functions": [{"name": "f", "cpu_instructions": `+itoa(int64(cpu))+`, "read_bytes": 10, "write_bytes": 10}]}`)
	}
	ref := snap("ref.json", "testnet", `"commit_sha": "deadbeef", "generated_at": "2026-01-01T00:00:00Z", `, 100)
	base := snap("base.json", "testnet", "", 190)
	newSnap := writeFile(t, dir, "new.json", `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-12-01T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 200, "read_bytes": 10, "write_bytes": 10}, {"name": "g", "cpu_instructions": 5, "read_bytes": 1, "write_bytes": 1}]}`)
	otherNet := snap("other.json", "mainnet", `"generated_at": "2026-01-01T00:00:00Z", `, 100)

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout []string
		wantStderr string
	}{
		{name: "informational section", args: []string{"--reference", ref}, want: exitOK, wantStdout: []string{
			"### Change since the reference\n\n**Reference:** commit deadbeef, measured 2026-01-01T00:00:00Z (1 function)",
			"| f | CPUInstructions | 100 | 200 | 100 | 100.00% |",
		}},
		{name: "reason names the reference flag", args: []string{"--reference", ref, "--max-reference-delta-pct", "50"}, want: exitRegression, wantStdout: []string{"### Change since the reference"}, wantStderr: "+100.00% > 50% (--max-reference-delta-pct)"},
		{name: "lists functions missing from the reference", args: []string{"--reference", ref}, want: exitOK, wantStdout: []string{
			"Not in the reference: g.",
		}},
		{name: "fails above the reference limit", args: []string{"--reference", ref, "--max-reference-delta-pct", "50"}, want: exitRegression, wantStderr: "Failing: a cost rose by more than --max-reference-delta-pct 50% since the reference."},
		{name: "passes within the reference limit", args: []string{"--reference", ref, "--max-reference-delta-pct", "150"}, want: exitOK},
		{name: "another network is compared as new", args: []string{"--reference", otherNet, "--max-reference-delta-pct", "1"}, want: exitOK, wantStdout: []string{"The reference was measured on mainnet, not testnet, so every function is compared as new."}, wantStderr: `Warning: the reference was measured on "mainnet"`},
		{name: "limit needs a reference", args: []string{"--max-reference-delta-pct", "10"}, want: exitError, wantStderr: "--max-reference-delta-pct needs --reference."},
		{name: "negative limit", args: []string{"--reference", ref, "--max-reference-delta-pct", "-1"}, want: exitError},
		{name: "missing reference file", args: []string{"--reference", dir + "/missing.json"}, want: exitError},
		{name: "reference and new both on standard input", args: []string{"--reference", "-", "--new", "-"}, want: exitError, wantStderr: "Standard input can be used with - only once"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{"--baseline", base, "--cap-warning-pct", "0"}, tt.args...)
			if !strings.Contains(strings.Join(tt.args, " "), "--new") {
				args = append(args, "--new", newSnap)
			}
			var stdout, stderr strings.Builder
			got := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			require.Equal(t, tt.want, got, "stderr: %s", stderr.String())
			for _, w := range tt.wantStdout {
				assert.Contains(t, stdout.String(), w)
			}
			if tt.wantStderr != "" {
				assert.Contains(t, stderr.String(), tt.wantStderr)
			}
		})
	}
}
