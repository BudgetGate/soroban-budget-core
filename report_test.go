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

// The header names the baseline and the new snapshot, gives the core and protocol versions and
// function counts, and warns on network and time mismatches.
func TestFormatReportHeader(t *testing.T) {
	current := &Snapshot{
		SchemaVersion: CurrentSchemaVersion,
		Network:       "testnet",
		GeneratedAt:   "2026-11-09T12:30:00+02:00",
		CommitSHA:     "abcdef1234567890",
		Functions:     []FunctionCost{{Name: "f"}, {Name: "g"}},
	}
	older := &Snapshot{
		SchemaVersion: CurrentSchemaVersion,
		Network:       "testnet",
		GeneratedAt:   "2026-11-01T10:30:00Z",
		CommitSHA:     "1234567890",
		Functions:     []FunctionCost{{Name: "f"}},
	}
	oldMeta := &Snapshot{SchemaVersion: "1.0", Network: "testnet", GeneratedAt: "", CommitSHA: "dynamic", Functions: []FunctionCost{{Name: "f"}}}
	mainnet := &Snapshot{
		SchemaVersion: CurrentSchemaVersion,
		Network:       "main<b>net",
		GeneratedAt:   "2026-11-09T10:30:00Z",
		CommitSHA:     "abcdef",
		Functions:     []FunctionCost{{Name: "f"}},
	}

	tests := []struct {
		name      string
		baseline  *Snapshot
		newSnap   *Snapshot
		protocol  int
		want      []string
		wantNotIn []string
	}{
		{
			name:     "current snapshots",
			baseline: current,
			newSnap:  older,
			protocol: 29,
			want: []string{
				"**Baseline:** commit abcdef1, network testnet, measured 2026-11-09T10:30:00Z (2 functions)",
				"**New snapshot:** commit 1234567, network testnet, measured 2026-11-01T10:30:00Z (1 function)",
				"**Core:** dev · protocol 29",
				"Time gap",
			},
			wantNotIn: []string{"not recorded", "Network mismatch"},
		},
		{
			name:     "old metadata says not recorded",
			baseline: oldMeta,
			newSnap:  oldMeta,
			protocol: 29,
			want: []string{
				"**Baseline:** commit not recorded, network not recorded, measured not recorded (1 function)",
				"**New snapshot:** commit not recorded, network not recorded, measured not recorded (1 function)",
			},
			wantNotIn: []string{"testnet", "dynamic"},
		},
		{
			name:     "first run with an empty baseline",
			baseline: &Snapshot{SchemaVersion: CurrentSchemaVersion},
			newSnap:  current,
			protocol: 0,
			want: []string{
				"**Baseline:** no functions yet (first run)",
				"**New snapshot:** commit abcdef1, network testnet, measured 2026-11-09T10:30:00Z (2 functions)",
				"protocol not read",
			},
		},
		{
			name:     "network mismatch and escaping",
			baseline: mainnet,
			newSnap:  current,
			protocol: 29,
			want: []string{
				"network main&lt;b&gt;net",
				"Network mismatch",
			},
			wantNotIn: []string{"<b>", "Time gap"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := FormatReportHeader(tt.baseline, tt.newSnap, tt.protocol)
			for _, w := range tt.want {
				assert.Contains(t, out, w)
			}
			for _, w := range tt.wantNotIn {
				assert.NotContains(t, out, w)
			}
		})
	}
}

// The header appears in the run's report above the summary line.
func TestRunReportHeader(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	next := filepath.Join(dir, "new.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-11-09T12:00:00Z","commit_sha":"abcdef1234","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`), 0o644))
	require.NoError(t, os.WriteFile(next, []byte(`{"schema_version":"2.0","network":"testnet","generated_at":"2026-11-09T12:05:00Z","commit_sha":"1234567890","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`), 0o644))

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", base, "--new", next, "--cap-warning-pct", "0", "--rpc-url", "http://127.0.0.1:9"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	out := stdout.String()
	assert.True(t, strings.HasPrefix(out, "**Baseline:** commit abcdef1, network testnet, measured 2026-11-09T12:00:00Z (1 function)\n"), out)
	assert.Contains(t, out, "**New snapshot:** commit 1234567, network testnet, measured 2026-11-09T12:05:00Z (1 function)")
	assert.Less(t, strings.Index(out, "**New snapshot:**"), strings.Index(out, "**No changes"))
}
