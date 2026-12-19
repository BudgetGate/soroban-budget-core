//go:build testnet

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

// TestLiveCounterFixtureMeasurements runs the same live check as the weekly Counter check
// workflow, directly against the committed counter fixtures on testnet. It is excluded from the
// default test suite by the "testnet" build tag, so offline tests never touch the network.
//
// The expected values are the committed snapshots in testdata/counter. If a testnet reset or a
// protocol change makes them differ, recover with testdata/counter/redeploy.sh and update the
// committed snapshots from that run; do not edit the expectations by hand.
func TestLiveCounterFixtureMeasurements(t *testing.T) {
	dir := t.TempDir()
	emptyPath := writeFile(t, dir, "empty.json", `{"schema_version":"2.0","functions":[]}`)
	v1Fixture := filepath.Join("testdata", "counter", "fixture_v1.json")
	v2Fixture := filepath.Join("testdata", "counter", "fixture_v2.json")

	committed := func(name string) *Snapshot {
		t.Helper()
		f, err := os.Open(filepath.Join("testdata", "counter", name))
		require.NoError(t, err)
		defer f.Close()
		s, err := ParseSnapshot(f)
		require.NoError(t, err)
		require.NotEmpty(t, s.Functions, name)
		return s
	}
	readMeasured := func(path string) *Snapshot {
		t.Helper()
		f, err := os.Open(path)
		require.NoError(t, err)
		defer f.Close()
		s, err := ParseSnapshot(f)
		require.NoError(t, err)
		return s
	}
	checkFunctions := func(t *testing.T, got, want *Snapshot) {
		t.Helper()
		require.Len(t, got.Functions, len(want.Functions))
		for i, wantFn := range want.Functions {
			gotFn := got.Functions[i]
			assert.Equal(t, wantFn.Name, gotFn.Name, "functions[%d].name", i)
			assert.Equal(t, wantFn.FixtureID, gotFn.FixtureID, "functions[%d].fixture_id", i)
			assert.Equal(t, wantFn.CPUInstructions, gotFn.CPUInstructions, "%s cpu_instructions", wantFn.Name)
			assert.Equal(t, wantFn.ReadBytes, gotFn.ReadBytes, "%s read_bytes", wantFn.Name)
			assert.Equal(t, wantFn.WriteBytes, gotFn.WriteBytes, "%s write_bytes", wantFn.Name)
			assert.Equal(t, wantFn.ReadEntries, gotFn.ReadEntries, "%s read_entries", wantFn.Name)
			assert.Equal(t, wantFn.WriteEntries, gotFn.WriteEntries, "%s write_entries", wantFn.Name)
		}
	}
	runCore := func(t *testing.T, args []string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	// First measure v1 from an empty baseline; that snapshot becomes the baseline for v2.
	v1Baseline := filepath.Join(dir, "measured_v1.json")
	code, stdout, stderr := runCore(t, []string{"--baseline", emptyPath, "--fixture", v1Fixture, "--output-json", v1Baseline})
	require.Equal(t, exitOK, code, "v1 from empty baseline\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	checkFunctions(t, readMeasured(v1Baseline), committed("snapshot_v1.json"))

	tests := []struct {
		name      string
		fixture   string
		wantExit  int
		committed string
	}{
		{name: "v1 against its own snapshot passes", fixture: v1Fixture, wantExit: exitOK, committed: "snapshot_v1.json"},
		{name: "v2 against the v1 snapshot regresses", fixture: v2Fixture, wantExit: exitRegression, committed: "snapshot_v2.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := filepath.Join(dir, "measured_"+tt.committed)
			code, stdout, stderr := runCore(t, []string{"--baseline", v1Baseline, "--fixture", tt.fixture, "--output-json", out})
			assert.Equal(t, tt.wantExit, code, "stdout:\n%s\nstderr:\n%s", stdout, stderr)
			checkFunctions(t, readMeasured(out), committed(tt.committed))
		})
	}
}
