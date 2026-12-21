package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseArgs(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(config, []byte(`{"max-delta-pct": 25, "sort": "change"}`), 0o644))
	tests := []struct {
		name       string
		args       []string
		wantDone   bool
		wantCode   int
		wantStdout string
		wantStderr string
		wantDelta  float64
		wantSort   string
	}{
		{name: "defaults", args: []string{"--new", "x.json"}, wantDelta: 10, wantSort: "fixture"},
		{name: "help", args: []string{"-h"}, wantDone: true, wantCode: exitOK, wantStdout: "Usage: budget-core"},
		{name: "unknown flag", args: []string{"--nosuch"}, wantDone: true, wantCode: exitError, wantStderr: "Unknown option --nosuch."},
		{name: "config file fills what was not given", args: []string{"--config", config, "--new", "x.json"}, wantDelta: 25, wantSort: "change"},
		{name: "the command line wins over the config file", args: []string{"--config", config, "--max-delta-pct", "5", "--new", "x.json"}, wantDelta: 5, wantSort: "change"},
		{name: "missing config file", args: []string{"--config", filepath.Join(dir, "missing.json")}, wantDone: true, wantCode: exitError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			_, o, code, done := parseArgs(tt.args, &stdout, &stderr)
			assert.Equal(t, tt.wantDone, done, "stderr: %s", stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if done {
				assert.Equal(t, tt.wantCode, code)
				return
			}
			assert.Equal(t, tt.wantDelta, *o.maxDeltaPct)
			assert.Equal(t, tt.wantSort, *o.sortOrder)
		})
	}
}
