package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	return p
}

func TestShowSnapshotTable(t *testing.T) {
	code, out, errOut := runCLI(t, "show", "testdata/snapshot_testnet.json")
	require.Equal(t, exitOK, code, errOut)
	assert.Empty(t, errOut)
	for _, want := range []string{
		"Schema: 2.0",
		"Network: testnet",
		"Generated at: 2026-10-26T23:21:33Z",
		"Commit: not reported",
		"Functions: 2",
		"| Function | CPU Instructions | Memory (bytes) | Read Bytes | Write Bytes | Read Entries | Write Entries | % of Network Cap |",
		"| balance_check | 91406 | not reported | 144 | 0 | 2 | 0 | 0.50% |",
		"| transfer_to_contract | 218663 | not reported | 144 | 368 | 3 | 2 | 1.00% |",
	} {
		assert.Contains(t, out, want)
	}
}

func TestShowUnknownAndOldCapValues(t *testing.T) {
	snap := `{
  "schema_version": "1.0",
  "network": "testnet",
  "generated_at": "",
  "commit_sha": "",
  "functions": [
    {"name": "old", "cpu_instructions": 10, "memory_bytes": 99, "read_bytes": 1, "write_bytes": 2, "pct_of_network_cap": 0},
    {"name": "a|b<c>", "cpu_instructions": 20, "memory_bytes": null, "read_bytes": 1, "write_bytes": 2, "read_entries": null, "write_entries": null, "pct_of_network_cap": 0.25}
  ]
}`
	file := writeTemp(t, "old.json", snap)
	code, out, errOut := runCLI(t, "show", file)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "Generated at: not reported")
	assert.Contains(t, out, "| old | 10 | 99 | 1 | 2 | not reported | not reported | not recorded |")
	assert.Contains(t, out, `| a\|b&lt;c&gt; | 20 | not reported | 1 | 2 | not reported | not reported | 0.25% |`, "names are escaped as in the report")
}

func TestShowSort(t *testing.T) {
	snap := `{"schema_version":"2.0","network":"testnet","generated_at":"2026-01-01T00:00:00Z","functions":[
		{"name":"beta","cpu_instructions":30,"memory_bytes":null,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0,"pct_of_network_cap":1},
		{"name":"alpha","cpu_instructions":10,"memory_bytes":5,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0,"pct_of_network_cap":1},
		{"name":"gamma","cpu_instructions":20,"memory_bytes":null,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0,"pct_of_network_cap":1}
	]}`
	file := writeTemp(t, "s.json", snap)
	rows := func(args ...string) []string {
		code, out, errOut := runCLI(t, append([]string{"show", file}, args...)...)
		require.Equal(t, exitOK, code, errOut)
		var names []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| Function") && !strings.HasPrefix(line, "|---") {
				names = append(names, strings.TrimSpace(strings.Split(line, "|")[1]))
			}
		}
		return names
	}
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows(), "default sorts by name")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows("--sort", "name"))
	assert.Equal(t, []string{"beta", "gamma", "alpha"}, rows("--sort", "cpu_instructions"), "metrics sort highest first")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows("--sort=memory_bytes"), "missing metrics sort last")
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, rows("--sort", "memory_bytes"))
}

func TestShowUsageErrors(t *testing.T) {
	for _, tc := range []struct{ args []string }{
		{[]string{"show"}},
		{[]string{"show", "testdata/snapshot_testnet.json", "extra.json"}},
		{[]string{"show", "testdata/snapshot_testnet.json", "--sort", "nope"}},
		{[]string{"show", "testdata/snapshot_testnet.json", "--bogus"}},
	} {
		code, out, errOut := runCLI(t, tc.args...)
		assert.Equal(t, exitError, code)
		assert.Empty(t, out)
		assert.NotEmpty(t, errOut)
	}
	code, _, errOut := runCLI(t, "show", "no-such-file.json")
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "Error reading snapshot")
}

func TestMigrateOldSnapshot(t *testing.T) {
	old := `{"schema_version":"1.0","network":"testnet","generated_at":"2025-01-01T00:00:00Z","commit_sha":"abc","functions":[
		{"name":"f","cpu_instructions":1000,"memory_bytes":12,"read_bytes":1,"write_bytes":2,"pct_of_network_cap":0}
	]}`
	in := writeTemp(t, "old.json", old)
	outPath := filepath.Join(t.TempDir(), "new.json")
	code, _, errOut := runCLI(t, "migrate", in, "--output", outPath)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "cpu_instructions in 1.0 snapshots include the RPC's simulation padding")
	assert.Contains(t, errOut, "not comparable")
	assert.Contains(t, errOut, "nothing is estimated")

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var s Snapshot
	require.NoError(t, json.Unmarshal(data, &s))
	assert.Equal(t, "2.0", s.SchemaVersion)
	require.Len(t, s.Functions, 1)
	assert.Equal(t, int64(1000), s.Functions[0].CPUInstructions, "CPU kept as recorded, not guessed")
	assert.NotNil(t, s.Functions[0].MemoryBytes)
	assert.Nil(t, s.Functions[0].ReadEntries, "missing entry counts stay unknown")
	assert.Nil(t, s.Functions[0].WriteEntries)
	assert.Contains(t, string(data), `"read_entries": null`)
	assert.Contains(t, string(data), `"write_entries": null`)
}

func TestMigrateCurrentSnapshotCopiedUnchanged(t *testing.T) {
	cur := "{\"schema_version\":\"2.0\",\"network\":\"testnet\",\"generated_at\":\"2026-01-01T00:00:00Z\",\"commit_sha\":\"\",\"functions\":[]}\n"
	in := writeTemp(t, "cur.json", cur)
	outPath := filepath.Join(t.TempDir(), "out.json")
	code, _, errOut := runCLI(t, "migrate", in, "--output", outPath)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Already current")
	got, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Equal(t, cur, string(got))
}

func TestMigrateHistoryFile(t *testing.T) {
	hist := `{
  "snapshots": [
    {"schema_version": "1.0", "network": "testnet", "generated_at": "2025-01-01T00:00:00Z", "commit_sha": "", "functions": [{"name": "a", "cpu_instructions": 5, "memory_bytes": 1, "read_bytes": 0, "write_bytes": 0}]},
    {"schema_version": "2.0", "network": "testnet", "generated_at": "2026-01-01T00:00:00Z", "commit_sha": "", "functions": []}
  ]
}`
	in := writeTemp(t, "history.json", hist)
	outPath := filepath.Join(t.TempDir(), "history-out.json")
	code, _, errOut := runCLI(t, "migrate", in, "--output", outPath)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Migrated 1 of 2 snapshots; 1 were already current")
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var parsed struct {
		Snapshots []Snapshot `json:"snapshots"`
	}
	require.NoError(t, json.Unmarshal(data, &parsed))
	require.Len(t, parsed.Snapshots, 2)
	assert.Equal(t, "2.0", parsed.Snapshots[0].SchemaVersion)
	assert.Nil(t, parsed.Snapshots[0].Functions[0].ReadEntries)
	assert.Equal(t, "2.0", parsed.Snapshots[1].SchemaVersion)
}

func TestMigrateErrors(t *testing.T) {
	bad := writeTemp(t, "v3.json", `{"schema_version":"3.0","functions":[]}`)
	outPath := filepath.Join(t.TempDir(), "out.json")
	code, out, errOut := runCLI(t, "migrate", bad, "--output", outPath)
	assert.Equal(t, exitError, code)
	assert.Empty(t, out)
	assert.Contains(t, errOut, "unsupported snapshot schema_version")
	code, _, _ = runCLI(t, "migrate", bad)
	assert.Equal(t, exitError, code, "--output is required")
	assert.NoFileExists(t, outPath)
}

func TestInspectCommittedFixtures(t *testing.T) {
	code, out, errOut := runCLI(t, "inspect", "testdata/fixture.json")
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "Entry 1: balance_check")
	assert.Contains(t, out, "source: GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	assert.Contains(t, out, "contract: CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC")
	assert.Contains(t, out, "function: balance")
	assert.Contains(t, out, "auth entries: 0")
	assert.Contains(t, out, "Entry 2: transfer_to_contract")
	assert.Contains(t, out, "args: [GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ, CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC, 10000000]")
	assert.Contains(t, out, "auth entries: 1")

	code, out, errOut = runCLI(t, "inspect", "testdata/counter/fixture_v1.json")
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "function: bump")
}

func TestInspectBadEntryContinuesAndExitsTwo(t *testing.T) {
	bad := `[
		{"name": "broken", "fixture_id": "b", "xdr": "AAAA"},
		{"name": "good", "fixture_id": "g", "xdr": "AAAAAgAAAAB6WJBvRbhByu1v17qJ+EEGk2YGFdQ4ZMaO1IWybkY6rwAAAGQAUmjIAAAAPAAAAAAAAAAAAAAAAQAAAAAAAAAYAAAAAAAAAAH3fZJdSv75UNcYWSIncRzYnbELIgD+/P5WJkiQnhQAawAAAARidW1wAAAAAAAAAAAAAAAAAAAAAA=="}
	]`
	file := writeTemp(t, "bad.json", bad)
	code, out, errOut := runCLI(t, "inspect", file)
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "")
	assert.Contains(t, out, "Entry 1: broken")
	assert.Contains(t, out, "error:")
	assert.Contains(t, out, "Entry 2: good")
	assert.Contains(t, out, "function: bump")
}

func TestReadableScValTypes(t *testing.T) {
	b := true
	i32 := xdr.Int32(-7)
	v := scVec(scSym("a"), xdr.ScVal{Type: xdr.ScValTypeScvBool, B: &b}, xdr.ScVal{Type: xdr.ScValTypeScvI32, I32: &i32})
	assert.Equal(t, "[a, true, -7]", readableScVal(v))

	str := xdr.ScString("v\n")
	m := scMap(scSym("k"), xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &str})
	assert.Equal(t, `{k: "v\n"}`, readableScVal(m))
	assert.Equal(t, "10000000", readableScVal(xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: 0, Lo: 10000000}}))
	assert.Equal(t, "-1", readableScVal(xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &xdr.Int128Parts{Hi: -1, Lo: ^xdr.Uint64(0)}}))
	raw := xdr.ScBytes{10, 11}
	assert.Equal(t, "0x0a0b", readableScVal(xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &raw}))
}
