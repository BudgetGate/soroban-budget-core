package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func idSnapshot(network string, ids ...string) string {
	fns := make([]string, len(ids))
	for i, id := range ids {
		fns[i] = fmt.Sprintf(`{"name": "f%d", "fixture_id": %q, "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}`, i, id)
	}
	meta := ""
	if network != "" {
		meta = fmt.Sprintf(`"network": %q, "generated_at": "2026-12-21T00:00:00Z", `, network)
	}
	return `{"schema_version": "2.0", ` + meta + `"functions": [` + strings.Join(fns, ", ") + `]}`
}

func TestRunFixtureIDChanged(t *testing.T) {
	rpc := paddingRPC(t, 91406, 50000)
	defer rpc.Close()
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	tests := []struct {
		name           string
		baseline, next string
		// wantWarnings is the number of "fixture_id" warning lines; 0 means none and no note.
		wantWarnings int
		wantStderr   string
		wantNote     string
	}{
		{name: "changed", baseline: idSnapshot("", "a"), next: idSnapshot("", "b"), wantWarnings: 1,
			wantStderr: `Warning: function "f0" has fixture_id "a" in the baseline and "b" in the new snapshot, so its cost may come from a different call; check that the new call is the intended one, then update the baseline.`,
			wantNote:   "A different `fixture_id` than in the baseline: `f0` (`a` in the baseline, `b` now)."},
		{name: "same", baseline: idSnapshot("", "a"), next: idSnapshot("", "a")},
		{name: "empty in the baseline", baseline: idSnapshot("", ""), next: idSnapshot("", "b")},
		{name: "empty in the new snapshot", baseline: idSnapshot("", "a"), next: idSnapshot("", "")},
		{name: "different networks compare as new", baseline: idSnapshot("mainnet", "a"), next: idSnapshot("testnet", "b")},
		{name: "five are listed", baseline: idSnapshot("", "a", "a", "a", "a", "a"), next: idSnapshot("", "b", "b", "b", "b", "b"), wantWarnings: 5,
			wantNote: "`f4` (`a` in the baseline, `b` now). The cost change may come from a different call"},
		{name: "six get one summary", baseline: idSnapshot("", "a", "a", "a", "a", "a", "a"), next: idSnapshot("", "b", "b", "b", "b", "b", "b"), wantWarnings: 1,
			wantStderr: `Warning: 6 functions have a different fixture_id than in the baseline ("f0", "f1", "f2" and 3 more)`,
			wantNote:   "6 functions have a different `fixture_id` than in the baseline (`f0`, `f1`, `f2` and 3 more)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := write("base.json", tt.baseline)
			next := write("new.json", tt.next)
			var plainOut, plainErr bytes.Buffer
			// The same comparison with fixture_ids removed is the reference: the warning must not
			// change the exit code or the table.
			strip := func(s string) string {
				var snap map[string]any
				require.NoError(t, json.Unmarshal([]byte(s), &snap))
				for _, fn := range snap["functions"].([]any) {
					delete(fn.(map[string]any), "fixture_id")
				}
				b, err := json.Marshal(snap)
				require.NoError(t, err)
				return string(b)
			}
			plainBase := write("plain-base.json", strip(tt.baseline))
			plainNew := write("plain-new.json", strip(tt.next))
			wantCode := run(context.Background(), []string{"--baseline", plainBase, "--new", plainNew, "--rpc-url", rpc.URL}, strings.NewReader(""), &plainOut, &plainErr)

			var stdout, stderr bytes.Buffer
			got := run(context.Background(), []string{"--baseline", base, "--new", next, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, wantCode, got, "stderr: %s", stderr.String())
			assert.Equal(t, tt.wantWarnings, strings.Count(stderr.String(), "fixture_id"), "stderr: %s", stderr.String())
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.wantNote == "" {
				assert.NotContains(t, stdout.String(), "fixture_id")
				assert.Equal(t, plainOut.String(), stdout.String())
			} else {
				assert.Contains(t, stdout.String(), tt.wantNote)
				assert.Equal(t, plainOut.String(), strings.Replace(stdout.String(), "\n"+noteLine(stdout.String(), tt.wantNote)+"\n", "", 1), "only the note is added")
			}
		})
	}
}

// noteLine returns the line of report that contains want.
func noteLine(report, want string) string {
	for _, line := range strings.Split(report, "\n") {
		if strings.Contains(line, want) {
			return line
		}
	}
	return ""
}

// A fixture run records each entry's fixture_id as written; changing the call does not change it.
func TestFixtureRunCopiesFixtureID(t *testing.T) {
	rpc := paddingRPC(t, 91406, 50000)
	defer rpc.Close()
	dir := t.TempDir()
	xdr := validFixtureXDR(t)
	fixture := filepath.Join(dir, "fixture.json")
	require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "written by hand", "xdr": "`+xdr+`"}]`), 0o644))
	out := filepath.Join(dir, "snapshot.json")
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--fixture", fixture, "--output-json", out, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, "stderr: %s", stderr.String())
	b, err := os.ReadFile(out)
	require.NoError(t, err)
	var snap Snapshot
	require.NoError(t, json.Unmarshal(b, &snap))
	require.Len(t, snap.Functions, 1)
	assert.Equal(t, "written by hand", snap.Functions[0].FixtureID)
}
