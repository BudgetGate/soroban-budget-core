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

func TestRunAccept(t *testing.T) {
	dir := t.TempDir()

	basePath := filepath.Join(dir, "base.json")
	newPath := filepath.Join(dir, "new.json")
	outPath := filepath.Join(dir, "out.json")
	diffNetPath := filepath.Join(dir, "diff_net.json")
	diffVerPath := filepath.Join(dir, "diff_ver.json")

	baseJSON := `{
		"schema_version": "2.0",
		"network": "testnet",
		"generated_at": "2026-08-06T12:00:00Z",
		"commit_sha": "abc1234",
		"functions": [
			{
				"name": "transfer",
				"fixture_id": "t1",
				"cpu_instructions": 1000,
				"read_bytes": 200,
				"write_bytes": 100,
				"read_entries": 3,
				"write_entries": 2
			},
			{
				"name": "other",
				"fixture_id": "t2",
				"cpu_instructions": 500,
				"read_bytes": 100,
				"write_bytes": 50,
				"read_entries": 1,
				"write_entries": 1
			}
		]
	}`

	newJSON := `{
		"schema_version": "2.0",
		"network": "testnet",
		"generated_at": "2026-08-07T12:00:00Z",
		"commit_sha": "def5678",
		"functions": [
			{
				"name": "transfer",
				"fixture_id": "t1",
				"cpu_instructions": 2500,
				"read_bytes": 300,
				"write_bytes": 150,
				"read_entries": 4,
				"write_entries": 3
			},
			{
				"name": "other",
				"fixture_id": "t2",
				"cpu_instructions": 5000,
				"read_bytes": 1000,
				"write_bytes": 500,
				"read_entries": 10,
				"write_entries": 10
			},
			{
				"name": "brand_new",
				"fixture_id": "t3",
				"cpu_instructions": 300,
				"read_bytes": 50,
				"write_bytes": 25,
				"read_entries": 1,
				"write_entries": 1
			}
		]
	}`

	diffNetJSON := `{
		"schema_version": "2.0",
		"network": "mainnet",
		"generated_at": "2026-08-07T12:00:00Z",
		"commit_sha": "def5678",
		"functions": []
	}`

	diffVerJSON := `{
		"schema_version": "1.0",
		"network": "testnet",
		"generated_at": "2026-08-07T12:00:00Z",
		"commit_sha": "def5678",
		"functions": []
	}`

	require.NoError(t, os.WriteFile(basePath, []byte(baseJSON), 0o644))
	require.NoError(t, os.WriteFile(newPath, []byte(newJSON), 0o644))
	require.NoError(t, os.WriteFile(diffNetPath, []byte(diffNetJSON), 0o644))
	require.NoError(t, os.WriteFile(diffVerPath, []byte(diffVerJSON), 0o644))

	tests := []struct {
		name        string
		args        []string
		want        int
		wantStderr  string
		checkOutput func(t *testing.T, path string)
	}{
		{
			name: "help flag",
			args: []string{"-h"},
			want: exitOK,
		},
		{
			name:       "missing baseline",
			args:       []string{"--new", newPath, "--output", outPath, "--only", "transfer"},
			want:       exitError,
			wantStderr: "--baseline is required.",
		},
		{
			name:       "missing new",
			args:       []string{"--baseline", basePath, "--output", outPath, "--only", "transfer"},
			want:       exitError,
			wantStderr: "--new is required.",
		},
		{
			name:       "missing output",
			args:       []string{"--baseline", basePath, "--new", newPath, "--only", "transfer"},
			want:       exitError,
			wantStderr: "--output is required.",
		},
		{
			name:       "missing only",
			args:       []string{"--baseline", basePath, "--new", newPath, "--output", outPath},
			want:       exitError,
			wantStderr: "At least one --only function name must be specified.",
		},
		{
			name:       "network mismatch",
			args:       []string{"--baseline", basePath, "--new", diffNetPath, "--output", outPath, "--only", "transfer"},
			want:       exitError,
			wantStderr: "Error: network mismatch",
		},
		{
			name:       "schema version mismatch",
			args:       []string{"--baseline", basePath, "--new", diffVerPath, "--output", outPath, "--only", "transfer"},
			want:       exitError,
			wantStderr: "Error: schema version mismatch",
		},
		{
			name:       "unknown function name with close suggestion",
			args:       []string{"--baseline", basePath, "--new", newPath, "--output", outPath, "--only", "transfep"},
			want:       exitError,
			wantStderr: "Did you mean \"transfer\"?",
		},
		{
			name:       "accept single function regression and new function",
			args:       []string{"--baseline", basePath, "--new", newPath, "--output", outPath, "--only", "transfer", "--only", "brand_new"},
			want:       exitOK,
			wantStderr: "Accepted transfer",
			checkOutput: func(t *testing.T, path string) {
				f, err := os.Open(path)
				require.NoError(t, err)
				defer f.Close()
				s, err := ParseSnapshot(f)
				require.NoError(t, err)
				assert.Equal(t, "def5678", s.CommitSHA)
				require.Len(t, s.Functions, 3)
				// transfer should be updated from new snapshot (CPU 2500)
				assert.Equal(t, int64(2500), s.Functions[0].CPUInstructions)
				// other should remain untouched from baseline (CPU 500)
				assert.Equal(t, int64(500), s.Functions[1].CPUInstructions)
				// brand_new should be added (CPU 300)
				assert.Equal(t, int64(300), s.Functions[2].CPUInstructions)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), append([]string{"accept"}, tt.args...), strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stderr: %s", stderr.String())
			if tt.wantStderr != "" {
				assert.Contains(t, stderr.String(), tt.wantStderr)
			}
			if tt.checkOutput != nil {
				tt.checkOutput(t, outPath)
			}
		})
	}
}
