package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The snapshots in examples/token were written by core from the fixtures next to them, on
// testnet, by examples/token/deploy.sh. This test compares them offline, as
// TestCounterContractSnapshots does for the counter contract.
func TestExampleTokenSnapshots(t *testing.T) {
	v1 := filepath.Join("examples", "token", "snapshot_v1.json")
	v2 := filepath.Join("examples", "token", "snapshot_v2.json")
	// Serves the captured caps; no simulation happens with --new.
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	tests := []struct {
		name     string
		baseline string
		new      string
		want     int
		wantRows []string
		skipRows []string
	}{
		{
			name: "v2 regresses only in transfer", baseline: v1, new: v2, want: exitRegression,
			wantRows: []string{
				"| transfer | CPUInstructions | 666030 | 755162 |",
				"| transfer | WriteBytes | 296 | 568 |",
				"| transfer | ReadEntries | 4 | 6 |",
				"| transfer | WriteEntries | 2 | 4 |",
			},
			skipRows: []string{"| mint | CPUInstructions | 573339 | 573190 | -149 | -0.03% | 0.14% | ✅ OK |"},
		},
		{
			name: "v1 against itself passes", baseline: v1, new: v1, want: exitOK,
			wantRows: []string{"| transfer_from | WriteEntries | 3 | 3 | 0 | 0.00% |"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), []string{"--baseline", tt.baseline, "--new", tt.new, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			for _, row := range tt.wantRows {
				assert.Contains(t, stdout.String(), row)
			}
			for _, row := range tt.skipRows {
				// Rows that did not move are listed under "Unchanged", never as a regression.
				assert.NotContains(t, stdout.String(), strings.Replace(row, "✅ OK", "❌ REGRESSION", 1))
			}
		})
	}
}

// Both fixtures list the same five calls, once each, as the README says.
func TestExampleTokenFixtures(t *testing.T) {
	want := []string{"mint", "transfer", "approve", "transfer_from", "burn"}
	for _, name := range []string{"fixture_v1.json", "fixture_v2.json"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("examples", "token", name))
			require.NoError(t, err)
			var entries []FixtureEntry
			require.NoError(t, json.Unmarshal(data, &entries))
			var got []string
			for _, e := range entries {
				got = append(got, e.Name)
				assert.NotEmpty(t, e.XDR, e.Name)
			}
			assert.Equal(t, want, got)
		})
	}
}
