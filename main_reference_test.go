package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunReferenceBaseline(t *testing.T,)	{
	dir := t.TempDir()
	refSnap := writeFile(t, dir, "ref.json", `{
		"schema_version": "2.0",
		"network": "Test SDF Network ; September 2015",
		"commit_sha": "deadbeef",
		"created_at": "2026-01-01",
		"functions": [
			{"name": "f", "cpu_instructions": 100, "read_bytes": 10, "write_bytes": 10}
		]
	}`)
	baseSnap := writeFile(t, dir, "base.json", `{
		"schema_version": "2.0",
		"network": "Test SDF Network ; September 2015",
		"functions": [
			{"name": "f", "cpu_instructions": 150, "read_bytes": 15, "write_bytes": 15}
		]
	}`)
	newSnap := writeFile(t, dir, "new.json", `{
		"schema_version": "2.0",
		"network": "Test SDF Network ; September 2015",
		"functions": [
			{"name": "f", "cpu_instructions": 200, "read_bytes": 20, "write_bytes": 20}
		]
	}`)

	t.Run("informational reference section", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run([]string{"--baseline", baseSnap, "--new", newSnap, "--reference", refSnap}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "## Change since reference (commit deadbeef, 2026-01-01)")
		assert.Contains(t, out, "f")
	})

	t.Run("failing reference delta pct", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run([]string{"--baseline", baseSnap, "--new", newSnap, "--reference", refSnap, "--max-reference-delta-pct", "10"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitRegression, code, stderr.String())
	})

	t.Run("mismatched reference network", func(t *testing.T) {
		otherNetSnap := writeFile(t, dir, "other.json", `{
			"schema_version": "2.0",
			"network": "Other Network",
			"functions": []
		}`)
		var stdout, stderr strings.Builder
		code := run([]string{"--baseline", baseSnap, "--new", newSnap, "--reference", otherNetSnap}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "reference snapshot is from network")
	})
}
