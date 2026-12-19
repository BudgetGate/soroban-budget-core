package main

import (
	"bytes"
	"encoding/json"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunExitCodes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}

	snapshot := `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`
	base := write("base.json", snapshot)
	same := write("same.json", snapshot)
	withExtra := write("extra.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}, {"name": "g", "cpu_instructions": 5000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	regressed := write("regressed.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	badJSON := write("bad.json", `{bad`)
	badVersion := write("v3.json", `{"schema_version": "3.0", "functions": []}`)
	fixture := write("fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`)
	dupFixture := write("dup-fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}, {"name": "f", "fixture_id": "u", "xdr": "AAAA"}]`)
	// f twice, with different costs: either one would be a guess as the baseline.
	dupSnapshot := write("dup.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}, {"name": "f", "cpu_instructions": 9000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	// The same costs as base, measured on named networks. A snapshot without generated_at predates
	// real metadata, so its "testnet" is a placeholder and the network counts as unknown.
	onMainnet := write("mainnet.json", `{"schema_version": "2.0", "network": "mainnet", "generated_at": "2026-11-09T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	onTestnet := write("testnet.json", `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-11-09T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	placeholderTestnet := write("placeholder.json", `{"schema_version": "1.0", "network": "testnet", "generated_at": "", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	missing := filepath.Join(dir, "missing.json")
	rpcArchived := archivedRPC(t)
	defer rpcArchived.Close()

	// The fake RPC reports 91,406 actual instructions, so the fixture run regresses against base.
	rpcOK := paddingRPC(t, 91406, 50000)
	defer rpcOK.Close()
	rpcDown := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer rpcDown.Close()
	// Serves network caps but fails every simulation.
	rpcSimFails := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer rpcSimFails.Close()

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
		wantStderr string
	}{
		{name: "help", args: []string{"-h"}, want: exitOK},
		{name: "no change", args: []string{"--baseline", base, "--new", same}, want: exitOK, wantStdout: "| f | CPUInstructions | 1000 | 1000 |"},
		{name: "regression", args: []string{"--baseline", base, "--new", regressed}, want: exitRegression, wantStdout: "❌ REGRESSION"},
		{name: "function added", args: []string{"--baseline", base, "--new", withExtra}, want: exitOK, wantStdout: "| g | ReadEntries | n/a | 2 | n/a | n/a | 0.50% | 🆕 NEW |"},
		{name: "function removed", args: []string{"--baseline", withExtra, "--new", same}, want: exitOK, wantStdout: "| g | — | n/a | n/a | n/a | n/a | n/a | 🗑️ REMOVED |"},
		{name: "threshold above the rise", args: []string{"--baseline", base, "--new", regressed, "--max-delta-pct", "150"}, want: exitOK},
		{name: "absolute CPU limit exceeded", args: []string{"--baseline", base, "--new", regressed, "--max-delta-pct", "0", "--max-cpu-increase", "500"}, want: exitRegression, wantStdout: "❌ REGRESSION"},
		{name: "absolute CPU limit not exceeded", args: []string{"--baseline", base, "--new", regressed, "--max-delta-pct", "0", "--max-cpu-increase", "5000"}, want: exitOK},
		{name: "cap warning level from flag (does not fail by default)", args: []string{"--baseline", base, "--new", same, "--cap-warning-pct", "0.0001"}, want: exitOK, wantStdout: "⚠️ CAP WARNING"},
		{name: "negative threshold", args: []string{"--baseline", base, "--new", same, "--max-read-entries-increase", "-1"}, want: exitError, wantStderr: "Thresholds must not be negative."},
		{name: "NaN percentage threshold", args: []string{"--baseline", base, "--new", regressed, "--max-delta-pct", "NaN"}, want: exitError, wantStderr: "Thresholds must be finite numbers"},
		{name: "infinite cap warning threshold", args: []string{"--baseline", base, "--new", same, "--cap-warning-pct", "+Inf"}, want: exitError, wantStderr: "Thresholds must be finite numbers"},
		{name: "no arguments", args: nil, want: exitError, wantStderr: "Usage:"},
		{name: "undefined flag", args: []string{"--bogus"}, want: exitError, wantStderr: "Unknown option --bogus"},
		{name: "missing baseline file", args: []string{"--baseline", missing, "--new", same}, want: exitError, wantStderr: "Error opening baseline"},
		{name: "invalid baseline JSON", args: []string{"--baseline", badJSON, "--new", same}, want: exitError, wantStderr: "Error reading baseline"},
		{name: "unsupported baseline version", args: []string{"--baseline", badVersion, "--new", same}, want: exitError, wantStderr: "unsupported snapshot schema_version"},
		{name: "neither --new nor --fixture", args: []string{"--baseline", base}, want: exitError, wantStderr: "Must provide either --new or --fixture."},
		{name: "missing new snapshot", args: []string{"--baseline", base, "--new", missing}, want: exitError, wantStderr: "Error opening new snapshot"},
		{name: "unsupported new version", args: []string{"--baseline", base, "--new", badVersion}, want: exitError, wantStderr: "Error reading new snapshot"},
		{name: "missing fixture", args: []string{"--baseline", base, "--fixture", missing, "--rpc-url", rpcOK.URL}, want: exitError, wantStderr: "Error opening fixture"},
		{name: "invalid fixture JSON", args: []string{"--baseline", base, "--fixture", badJSON, "--rpc-url", rpcOK.URL}, want: exitError, wantStderr: "Error decoding fixture JSON"},
		{name: "RPC failure", args: []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpcSimFails.URL}, want: exitError, wantStderr: "Failed to measure resources for f"},
		{name: "archived contract state", args: []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpcArchived.URL}, want: exitError, wantStderr: "archived ledger entries (2)"},
		{name: "network caps unavailable, fixture", args: []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpcDown.URL}, want: exitError, wantStderr: "Error reading network caps"},
		{name: "network caps unavailable, --new", args: []string{"--baseline", base, "--new", same, "--rpc-url", rpcDown.URL}, want: exitError, wantStderr: "Error reading network caps"},
		{name: "offline --new with cap warnings off", args: []string{"--baseline", base, "--new", same, "--cap-warning-pct", "0", "--rpc-url", rpcDown.URL}, want: exitOK, wantStdout: "| f | CPUInstructions | 1000 | 1000 | 0 | 0.00% | n/a | ✅ OK |"},
		{name: "cap warning fails with --fail-on-cap-warning", args: []string{"--baseline", base, "--new", same, "--cap-warning-pct", "0.0001", "--fail-on-cap-warning"}, want: exitRegression, wantStdout: "⚠️ CAP WARNING", wantStderr: "--fail-on-cap-warning is set"},
		{name: "no cap warning with --fail-on-cap-warning", args: []string{"--baseline", base, "--new", same, "--fail-on-cap-warning"}, want: exitOK},
		{name: "--fail-on-cap-warning without warnings enabled", args: []string{"--baseline", base, "--new", same, "--cap-warning-pct", "0", "--fail-on-cap-warning"}, want: exitError, wantStderr: "--fail-on-cap-warning needs --cap-warning-pct above 0."},
		{name: "caps provenance under the table", args: []string{"--baseline", base, "--new", same}, want: exitOK, wantStdout: "% of Cap uses the network's per-transaction limits at protocol 29, ledger 5406471."},
		{name: "duplicate name in fixture", args: []string{"--baseline", base, "--fixture", dupFixture}, want: exitError, wantStderr: `Fixture entry "f" appears in`},
		{name: "duplicate name in new snapshot", args: []string{"--baseline", base, "--new", dupSnapshot}, want: exitError, wantStderr: `New snapshot has more than one function named "f"`},
		{name: "duplicate name in baseline is compared as new", args: []string{"--baseline", dupSnapshot, "--new", same}, want: exitOK, wantStdout: "| f | CPUInstructions | n/a | 1000 | n/a | n/a | 0.00% | 🆕 NEW |", wantStderr: `Warning: the baseline has more than one function named "f"`},
		{name: "baseline from another network is compared as new", args: []string{"--baseline", onMainnet, "--new", onTestnet}, want: exitOK, wantStdout: "The baseline was measured on mainnet, not testnet, so every function is compared as new.", wantStderr: `Warning: the baseline was measured on "mainnet" and the new snapshot on "testnet"`},
		{name: "same network compares", args: []string{"--baseline", onTestnet, "--new", onTestnet}, want: exitOK, wantStdout: "| f | CPUInstructions | 2000 | 2000 |"},
		{name: "placeholder network in an old baseline still compares", args: []string{"--baseline", placeholderTestnet, "--new", onMainnet}, want: exitOK, wantStdout: "| f | CPUInstructions | 1000 | 1000 |"},
		{name: "unknown network in the new snapshot still compares", args: []string{"--baseline", onMainnet, "--new", regressed}, want: exitRegression, wantStdout: "❌ REGRESSION"},
		{name: "fixture regresses", args: []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpcOK.URL}, want: exitRegression, wantStdout: "| f | CPUInstructions | 1000 | 91406 |", wantStderr: "Simulating transactions from fixture"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Point every run at the fake RPC unless the case picks its own, so no test reaches the network.
			args := tt.args
			if !slices.Contains(args, "--rpc-url") {
				args = append(slices.Clone(args), "--rpc-url", rpcOK.URL)
			}
			var stdout, stderr bytes.Buffer
			got := run(args, &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)

			// stdout carries the report and nothing else, so callers can use it as-is.
			// (TestRunOutputJSON covers the one error that comes after the report.)
			switch {
			case tt.name == "help":
				assert.True(t, strings.HasPrefix(stdout.String(), "budget-core compares"), "help goes to stdout")
				assert.Empty(t, stderr.String())
			case tt.want == exitError:
				assert.Empty(t, stdout.String())
			default:
				assert.True(t, strings.HasPrefix(stdout.String(), "| Function | Metric |"), "stdout: %q", stdout.String())
			}
		})
	}
}

// TestCounterContractSnapshots compares the snapshots core measured on testnet for the counter
// contract (testdata/counter): v2 adds storage writes and hashing, so every cost but read bytes rises.
func TestCounterContractSnapshots(t *testing.T) {
	v1 := filepath.Join("testdata", "counter", "snapshot_v1.json")
	v2 := filepath.Join("testdata", "counter", "snapshot_v2.json")
	// Serves the captured protocol-29 caps; no simulation happens with --new.
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	tests := []struct {
		name     string
		baseline string
		new      string
		want     int
		wantRows []string
	}{
		{
			name: "v1 to v2 regresses", baseline: v1, new: v2, want: exitRegression,
			wantRows: []string{
				"| bump | CPUInstructions | 291573 | 449005 | 157432 | 53.99% | 0.11% | ❌ REGRESSION |",
				"| bump | ReadBytes | 0 | 0 | 0 | 0.00% | 0.00% | ✅ OK |",
				"| bump | WriteBytes | 80 | 380 | 300 | 375.00% | 0.29% | ❌ REGRESSION |",
				"| bump | ReadEntries | 3 | 6 | 3 | 100.00% | 1.50% | ❌ REGRESSION |",
				"| bump | WriteEntries | 1 | 4 | 3 | 300.00% | 2.00% | ❌ REGRESSION |",
			},
		},
		{
			name: "v1 against itself passes", baseline: v1, new: v1, want: exitOK,
			wantRows: []string{"| bump | CPUInstructions | 291573 | 291573 | 0 | 0.00% | 0.07% | ✅ OK |"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run([]string{"--baseline", tt.baseline, "--new", tt.new, "--rpc-url", rpc.URL}, &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			for _, row := range tt.wantRows {
				assert.Contains(t, stdout.String(), row)
			}
		})
	}
}

// --version works alone and offline: no baseline, no fixture, and no network (the RPC URL here
// refuses connections, so any call would fail the run).
func TestVersionFlag(t *testing.T) {
	tests := []struct {
		name    string
		version string
		args    []string
		want    string
	}{
		{name: "default build", version: "dev", args: []string{"--version"}, want: "budget-core dev\n"},
		{name: "release build", version: "v0.2.4", args: []string{"--version"}, want: "budget-core v0.2.4\n"},
		{name: "single dash", version: "v0.2.4", args: []string{"-version"}, want: "budget-core v0.2.4\n"},
		{name: "no network call", version: "v0.2.4", args: []string{"--version", "--rpc-url", "http://127.0.0.1:9"}, want: "budget-core v0.2.4\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// version is set at link time in a release; tests stand in for that by assigning it.
			old := version
			version = tt.version
			t.Cleanup(func() { version = old })

			var stdout, stderr bytes.Buffer
			got := run(tt.args, &stdout, &stderr)
			assert.Equal(t, exitOK, got)
			assert.Equal(t, tt.want, stdout.String())
			assert.Empty(t, stderr.String())
		})
	}

	t.Run("does not weaken the required flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run(nil, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "Usage:")
	})
}

func TestEnvOrDefault(t *testing.T) {
	tests := []struct {
		name string
		env  *string
		want string
	}{
		{name: "unset", env: nil, want: defaultRPCURL},
		{name: "empty behaves as unset", env: ptr(""), want: defaultRPCURL},
		{name: "set", env: ptr("https://rpc.example/key"), want: "https://rpc.example/key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.env != nil {
				t.Setenv(rpcURLEnv, *tt.env)
			} else {
				// t.Setenv restores the original value when the test ends.
				t.Setenv(rpcURLEnv, "")
				require.NoError(t, os.Unsetenv(rpcURLEnv))
			}
			assert.Equal(t, tt.want, envOrDefault(rpcURLEnv, defaultRPCURL))
		})
	}
}

func ptr[T any](v T) *T { return &v }

// TestRPCURLEnvDefault checks the precedence flag > SOROBAN_RPC_URL > built-in default. Each fake
// RPC counts the requests it gets, so a run that reached the wrong URL fails the test.
func TestRPCURLEnvDefault(t *testing.T) {
	dir := t.TempDir()
	snapshot := filepath.Join(dir, "snap.json")
	require.NoError(t, os.WriteFile(snapshot, []byte(`{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`), 0o644))

	newRPC := func(hits *atomic.Int64) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			var req struct {
				Method string `json:"method"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			switch req.Method {
			case "getLedgerEntries":
				w.Write(capturedFile(t, "getledgerentries_config.json"))
			case "getNetwork":
				w.Write(capturedFile(t, "getnetwork.json"))
			default:
				w.WriteHeader(http.StatusInternalServerError)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}

	tests := []struct {
		name     string
		useEnv   bool
		useFlag  bool
		wantEnv  bool // the env URL's server must be the one reached
		wantFlag bool // the flag URL's server must be the one reached
	}{
		{name: "env only", useEnv: true, wantEnv: true},
		{name: "flag beats env", useEnv: true, useFlag: true, wantFlag: true},
		{name: "flag only", useFlag: true, wantFlag: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var envHits, flagHits atomic.Int64
			envSrv, flagSrv := newRPC(&envHits), newRPC(&flagHits)

			t.Setenv(rpcURLEnv, "")
			if tt.useEnv {
				t.Setenv(rpcURLEnv, envSrv.URL)
			}
			args := []string{"--baseline", snapshot, "--new", snapshot}
			if tt.useFlag {
				args = append(args, "--rpc-url", flagSrv.URL)
			}

			var stdout, stderr bytes.Buffer
			got := run(args, &stdout, &stderr)
			assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), "% of Cap uses the network's per-transaction limits")
			assert.Equal(t, tt.wantEnv, envHits.Load() > 0, "env server reached")
			assert.Equal(t, tt.wantFlag, flagHits.Load() > 0, "flag server reached")
		})
	}

	t.Run("an offline comparison makes no network call", func(t *testing.T) {
		var hits atomic.Int64
		srv := newRPC(&hits)
		t.Setenv(rpcURLEnv, srv.URL)

		var stdout, stderr bytes.Buffer
		got := run([]string{"--baseline", snapshot, "--new", snapshot, "--cap-warning-pct", "0"}, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stderr: %s", stderr.String())
		assert.Zero(t, hits.Load())
	})

	t.Run("stderr never shows the token", func(t *testing.T) {
		var hits atomic.Int64
		srv := newRPC(&hits)
		down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		downURL := down.URL
		down.Close()

		fixture := filepath.Join(dir, "fixture.json")
		require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`), 0o644))
		for _, base := range []string{srv.URL, downURL} {
			t.Setenv(rpcURLEnv, base+"/SECRET-TOKEN?apikey=SECRET-TOKEN")
			var stdout, stderr bytes.Buffer
			got := run([]string{"--baseline", snapshot, "--fixture", fixture}, &stdout, &stderr)
			assert.Equal(t, exitError, got)
			assert.Contains(t, stderr.String(), base)
			assert.NotContains(t, stderr.String(), "SECRET-TOKEN")
		}
	})

	t.Run("help does not print the value", func(t *testing.T) {
		t.Setenv(rpcURLEnv, "https://rpc.example/SECRET-TOKEN")
		var stdout, stderr bytes.Buffer
		assert.Equal(t, exitOK, run([]string{"-h"}, &stdout, &stderr))
		assert.Empty(t, stderr.String(), "help goes to stdout")
		assert.Contains(t, stdout.String(), rpcURLEnv)
		assert.NotContains(t, stdout.String(), "SECRET-TOKEN")
	})
}

func TestRunMultipleFixtures(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version":"2.0","functions":[]}`), 0o644))
	f1 := filepath.Join(dir, "a.json")
	f2 := filepath.Join(dir, "b.json")
	require.NoError(t, os.WriteFile(f1, []byte(`[{"name":"balance_check","fixture_id":"test_balance","xdr":"AAAA"}]`), 0o644))
	require.NoError(t, os.WriteFile(f2, []byte(`[{"name":"transfer_to_contract","fixture_id":"test_transfer_to_contract","xdr":"AAAA"}]`), 0o644))
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	got := run([]string{"--baseline", base, "--fixture", f1, "--fixture", f2, "--rpc-url", rpc.URL, "--cap-warning-pct", "0"}, &stdout, &stderr)
	assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	out := stdout.String()
	assert.Contains(t, out, "| balance_check | CPUInstructions |")
	assert.Contains(t, out, "| transfer_to_contract | CPUInstructions |")
	assert.Less(t, strings.Index(out, "| balance_check | CPUInstructions |"), strings.Index(out, "| transfer_to_contract | CPUInstructions |"))
}

func TestRunMultipleFixturesGlobDeterministicOrder(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version":"2.0","functions":[]}`), 0o644))
	fdir := filepath.Join(dir, "fx")
	require.NoError(t, os.MkdirAll(fdir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fdir, "b.json"), []byte(`[{"name":"b","fixture_id":"b","xdr":"AAAA"}]`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(fdir, "a.json"), []byte(`[{"name":"a","fixture_id":"a","xdr":"AAAA"}]`), 0o644))
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	got := run([]string{"--baseline", base, "--fixture", filepath.Join(fdir, "*.json"), "--rpc-url", rpc.URL, "--cap-warning-pct", "0"}, &stdout, &stderr)
	assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	out := stdout.String()
	assert.Less(t, strings.Index(out, "| a | CPUInstructions |"), strings.Index(out, "| b | CPUInstructions |"))
}

func TestRunMultipleFixturesDuplicateAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version":"2.0","functions":[]}`), 0o644))
	f1 := filepath.Join(dir, "one.json")
	f2 := filepath.Join(dir, "two.json")
	require.NoError(t, os.WriteFile(f1, []byte(`[{"name":"dup","fixture_id":"a","xdr":"AAAA"}]`), 0o644))
	require.NoError(t, os.WriteFile(f2, []byte(`[{"name":"dup","fixture_id":"b","xdr":"AAAA"}]`), 0o644))
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	got := run([]string{"--baseline", base, "--fixture", f1, "--fixture", f2, "--rpc-url", rpc.URL, "--cap-warning-pct", "0"}, &stdout, &stderr)
	assert.Equal(t, exitError, got)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), `Fixture entry "dup" appears in`)
	assert.Contains(t, stderr.String(), filepath.Base(f1))
	assert.Contains(t, stderr.String(), filepath.Base(f2))
}

func TestRunFixturePatternNoMatch(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version":"2.0","functions":[]}`), 0o644))
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	got := run([]string{"--baseline", base, "--fixture", filepath.Join(dir, "nope-*.json"), "--rpc-url", rpc.URL, "--cap-warning-pct", "0"}, &stdout, &stderr)
	assert.Equal(t, exitError, got)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "matched no files")
}

func TestRunOutputJSON(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 52, "read_entries": 0, "write_entries": 0}]}`), 0o644))
	fixture := filepath.Join(dir, "fixture.json")
	require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`), 0o644))
	// The fake RPC reports the same costs as base: 1,000 instructions, 144 read bytes, 52 write bytes, no entries.
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	tests := []struct {
		name       string
		out        string
		want       int
		wantStderr string
	}{
		{name: "written", out: filepath.Join(dir, "new.json"), want: exitOK},
		{name: "missing folders are created", out: filepath.Join(dir, "missing", "deeper", "new.json"), want: exitOK},
		{name: "path is a directory", out: dir, want: exitError, wantStderr: "Error writing --output-json: " + dir + " is a folder, not a file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			before := time.Now().UTC().Truncate(time.Second)
			got := run([]string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--output-json", tt.out, "--commit-sha", "abc1234"}, &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stderr: %s", stderr.String())
			assert.Contains(t, stderr.String(), tt.wantStderr)
			// The report is printed before the snapshot is written, so it is there either way.
			assert.True(t, strings.HasPrefix(stdout.String(), "| Function | Metric |"), "stdout: %q", stdout.String())
			if tt.want != exitOK {
				return
			}
			f, err := os.Open(tt.out)
			require.NoError(t, err)
			defer f.Close()
			s, err := ParseSnapshot(f)
			require.NoError(t, err)
			assert.Equal(t, CurrentSchemaVersion, s.SchemaVersion)
			require.Len(t, s.Functions, 1)
			assert.Equal(t, int64(1000), s.Functions[0].CPUInstructions)
			// Highest share of a cap: 144 read bytes of the 200,000 testnet limit.
			assert.InDelta(t, 0.072, s.Functions[0].PctOfNetworkCap, 1e-9)

			// Metadata: network from the RPC's passphrase, the --commit-sha value, and the time of the run.
			assert.Equal(t, "testnet", s.Network)
			assert.Equal(t, "abc1234", s.CommitSHA)
			generated, err := time.Parse(time.RFC3339, s.GeneratedAt)
			require.NoError(t, err)
			assert.False(t, generated.Before(before), "generated_at %s is before the run started", s.GeneratedAt)
			assert.WithinDuration(t, time.Now(), generated, time.Minute)
		})
	}
}
