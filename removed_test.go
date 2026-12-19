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

// Removed functions fail the run only with --fail-on-removed and are accepted by name with
// --allow-removed. Both fixtures and two snapshot files follow the same path.
func TestRunFailOnRemoved(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	fn := func(name string) string {
		return `{"name":"` + name + `","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}`
	}
	base := write("base.json", `{"schema_version":"2.0","functions":[`+fn("f")+`,`+fn("g")+`]}`)
	newOnlyF := write("only-f.json", `{"schema_version":"2.0","functions":[`+fn("f")+`]}`)
	emptyNew := write("empty.json", `{"schema_version":"2.0","functions":[]}`)
	noMatch := write("no-match.json", `{"schema_version":"2.0","functions":[`+fn("other")+`]}`)
	mainnetBase := write("mainnet.json", `{"schema_version":"2.0","network":"mainnet","generated_at":"2026-11-09T00:00:00Z","functions":[`+fn("f")+`,`+fn("g")+`]}`)
	testnetNew := write("testnet.json", `{"schema_version":"2.0","network":"testnet","generated_at":"2026-11-09T00:00:00Z","functions":[`+fn("f")+`]}`)
	dupBase := write("dup.json", `{"schema_version":"2.0","functions":[`+fn("f")+`,`+fn("f")+`]}`)
	dupNew := write("dup-new.json", `{"schema_version":"2.0","functions":[`+fn("f")+`]}`)
	fixture := write("fixture.json", `[{"name":"f","fixture_id":"t","xdr":"AAAA"}]`)

	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
		wantStderr string
		notStderr  string
	}{
		{
			name:       "removal passes without the flag",
			args:       []string{"--baseline", base, "--new", newOnlyF, "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStdout: "| g | — | n/a | n/a | n/a | n/a | n/a | 🗑️ REMOVED |",
		},
		{
			name:       "removal fails with --fail-on-removed",
			args:       []string{"--baseline", base, "--new", newOnlyF, "--fail-on-removed", "--rpc-url", rpc.URL},
			want:       exitRegression,
			wantStdout: "| g | — | n/a | n/a | n/a | n/a | n/a | ❌ REMOVED |",
			wantStderr: `functions removed: "g" and --fail-on-removed is set`,
		},
		{
			name:       "allowed removal passes",
			args:       []string{"--baseline", base, "--new", newOnlyF, "--fail-on-removed", "--allow-removed", "g", "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStdout: "| g | — | n/a | n/a | n/a | n/a | n/a | 🗑️ REMOVED (allowed) |",
			notStderr:  "Failing:",
		},
		{
			name:       "allow-removed warns when the function was not removed",
			args:       []string{"--baseline", base, "--new", base, "--fail-on-removed", "--allow-removed", "g", "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStderr: `Warning: --allow-removed names "g", which was not removed.`,
		},
		{
			name:       "allow-removed needs fail-on-removed",
			args:       []string{"--baseline", base, "--new", newOnlyF, "--allow-removed", "g", "--rpc-url", rpc.URL},
			want:       exitError,
			wantStderr: "--allow-removed needs --fail-on-removed.",
		},
		{
			name:       "works with a fixture run",
			args:       []string{"--baseline", base, "--fixture", fixture, "--fail-on-removed", "--rpc-url", rpc.URL},
			want:       exitRegression,
			wantStderr: `functions removed: "g"`,
		},
		{
			name:       "network mismatch clears the baseline and does not fail",
			args:       []string{"--baseline", mainnetBase, "--new", testnetNew, "--fail-on-removed", "--allow-removed", "g", "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStdout: "🆕 NEW",
			notStderr:  "Failing:",
		},
		{
			name:       "duplicate baseline names clear those functions and do not fail",
			args:       []string{"--baseline", dupBase, "--new", dupNew, "--fail-on-removed", "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStdout: "🆕 NEW",
			notStderr:  "Failing:",
		},
		{
			name:       "empty new snapshot warns",
			args:       []string{"--baseline", base, "--new", emptyNew, "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStdout: "Warning: the new snapshot has no functions; nothing was compared.",
			wantStderr: "Warning: the new snapshot has no functions; nothing was compared.",
		},
		{
			name:       "no matching function warns",
			args:       []string{"--baseline", base, "--new", noMatch, "--rpc-url", rpc.URL},
			want:       exitOK,
			wantStdout: "Warning: no function in the new snapshot matches the baseline; nothing was compared.",
			wantStderr: "Warning: no function in the new snapshot matches the baseline; nothing was compared.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.notStderr != "" {
				assert.NotContains(t, stderr.String(), tt.notStderr)
			}
			if tt.want == exitError {
				assert.Empty(t, stdout.String())
			}
		})
	}

	t.Run("only a name in allow-removed, nothing removed", func(t *testing.T) {
		// No other removals: the missing name is a warning, not a failure.
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", base, "--fail-on-removed", "--allow-removed", "nope", "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code)
		assert.True(t, strings.Contains(stderr.String(), `--allow-removed names "nope", which was not removed`))
	})
}
