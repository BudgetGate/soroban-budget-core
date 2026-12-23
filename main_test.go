package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	validXDR := validFixtureXDR(t)
	fixture := write("fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "`+validXDR+`"}]`)
	dupFixture := write("dup-fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "`+validXDR+`"}, {"name": "f", "fixture_id": "u", "xdr": "`+validXDR+`"}]`)
	// f twice, with different costs: either one would be a guess as the baseline.
	dupSnapshot := write("dup.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}, {"name": "f", "cpu_instructions": 9000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	// The same costs as base, measured on named networks. A snapshot without generated_at predates
	// real metadata, so its "testnet" is a placeholder and the network counts as unknown.
	onMainnet := write("mainnet.json", `{"schema_version": "2.0", "network": "mainnet", "generated_at": "2026-11-09T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	onTestnet := write("testnet.json", `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-11-09T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	placeholderTestnet := write("placeholder.json", `{"schema_version": "1.0", "network": "testnet", "generated_at": "", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	// base's costs and regressed's costs, recorded with fixture_ids that differ (#60).
	idOld := write("id-old.json", `{"schema_version": "2.0", "functions": [{"name": "f", "fixture_id": "old", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
	idNewRegressed := write("id-new-regressed.json", `{"schema_version": "2.0", "functions": [{"name": "f", "fixture_id": "new", "cpu_instructions": 2000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`)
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
		{name: "fixture_id changed warns and keeps the regression", args: []string{"--baseline", idOld, "--new", idNewRegressed}, want: exitRegression, wantStdout: "`f` (`old` in the baseline, `new` now)", wantStderr: `Warning: function "f" has fixture_id "old" in the baseline and "new" in the new snapshot`},
		{name: "fixture_id changed warns and keeps a pass", args: []string{"--baseline", idOld, "--new", idNewRegressed, "--max-delta-pct", "150"}, want: exitOK, wantStderr: `has fixture_id "old" in the baseline and "new"`},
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
		{name: "both --new and --fixture", args: []string{"--baseline", base, "--new", same, "--fixture", fixture}, want: exitError, wantStderr: "Provide only one of --new or --fixture."},
		{name: "no baseline compares against an empty baseline", args: []string{"--new", same}, want: exitOK, wantStdout: "🆕 NEW", wantStderr: "No --baseline: comparing against an empty baseline."},
		{name: "rpc-url without a scheme", args: []string{"--baseline", base, "--new", same, "--rpc-url", "soroban-testnet.stellar.org"}, want: exitError, wantStderr: "--rpc-url must be an absolute http(s) URL."},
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
		{name: "caps provenance under the table", args: []string{"--baseline", base, "--new", same}, want: exitOK, wantStdout: "% of Cap uses the network's per-transaction limits at protocol 29, ledger 6372492."},
		{name: "limits under the table", args: []string{"--baseline", base, "--new", same}, want: exitOK, wantStdout: "Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200."},
		{name: "show caps", args: []string{"--show-caps"}, want: exitOK, wantStdout: "Network: testnet"},
		{name: "show caps with baseline", args: []string{"--show-caps", "--baseline", base}, want: exitError, wantStderr: "--show-caps works alone"},
		{name: "stale baseline suggestion and fail-on-stale-baseline", args: []string{"--baseline", regressed, "--new", base, "--stale-baseline-pct", "10", "--fail-on-stale-baseline"}, want: exitRegression, wantStdout: "The baseline is generous for f", wantStderr: "--fail-on-stale-baseline is set."},
		{name: "duplicate name in fixture", args: []string{"--baseline", base, "--fixture", dupFixture}, want: exitError, wantStderr: `Fixture has more than one entry named "f"`},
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
			got := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
			if tt.name == "fixture regresses" {
				for _, want := range []string{"Measuring 1/1: f...", "Measured 1/1: f in ", "Measured 1 call in "} {
					assert.Contains(t, stderr.String(), want)
				}
			}

			// stdout carries the report and nothing else, so callers can use it as-is.
			// (TestRunOutputJSON covers the one error that comes after the report.)
			switch {
			case tt.name == "help":
				assert.True(t, strings.HasPrefix(stdout.String(), "budget-core compares"), "help goes to stdout")
				assert.Empty(t, stderr.String())
			case tt.want == exitError:
				assert.Empty(t, stdout.String())
			case tt.name == "show caps":
				assert.True(t, strings.HasPrefix(stdout.String(), "Network: testnet\n"), "stdout: %q", stdout.String())
				assert.Contains(t, stdout.String(), "protocol 29")
				assert.Contains(t, stdout.String(), "CPUInstructions 400000000")
			default:
				assert.True(t, strings.HasPrefix(stdout.String(), "**Baseline:**"), "stdout: %q", stdout.String())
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
			got := run(context.Background(), []string{"--baseline", tt.baseline, "--new", tt.new, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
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
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitOK, got)
			assert.Equal(t, tt.want, stdout.String())
			assert.Empty(t, stderr.String())
		})
	}

	t.Run("does not weaken the required flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run(context.Background(), nil, strings.NewReader(""), &stdout, &stderr)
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

// validFixtureXDR returns the xdr of the first entry in testdata/fixture.json: a real transaction
// envelope that passes fixture validation.
func validFixtureXDR(t *testing.T) string {
	t.Helper()
	var fixtures []FixtureEntry
	require.NoError(t, json.Unmarshal(capturedFile(t, "fixture.json"), &fixtures))
	require.NotEmpty(t, fixtures)
	return fixtures[0].XDR
}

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
			got := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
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
		got := run(context.Background(), []string{"--baseline", snapshot, "--new", snapshot, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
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
		require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "t", "xdr": "`+validFixtureXDR(t)+`"}]`), 0o644))
		for _, base := range []string{srv.URL, downURL} {
			t.Setenv(rpcURLEnv, base+"/SECRET-TOKEN?apikey=SECRET-TOKEN")
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), []string{"--baseline", snapshot, "--fixture", fixture}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, got)
			assert.Contains(t, stderr.String(), base)
			assert.NotContains(t, stderr.String(), "SECRET-TOKEN")
		}
	})

	t.Run("help does not print the value", func(t *testing.T) {
		t.Setenv(rpcURLEnv, "https://rpc.example/SECRET-TOKEN")
		var stdout, stderr bytes.Buffer
		assert.Equal(t, exitOK, run(context.Background(), []string{"-h"}, strings.NewReader(""), &stdout, &stderr))
		assert.Empty(t, stderr.String(), "help goes to stdout")
		assert.Contains(t, stdout.String(), rpcURLEnv)
		assert.NotContains(t, stdout.String(), "SECRET-TOKEN")
	})
}

func TestRunOutputJSON(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 52, "read_entries": 0, "write_entries": 0}]}`), 0o644))
	fixture := filepath.Join(dir, "fixture.json")
	require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "t", "xdr": "`+validFixtureXDR(t)+`"}]`), 0o644))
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
			got := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--output-json", tt.out, "--commit-sha", "abc1234"}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stderr: %s", stderr.String())
			assert.Contains(t, stderr.String(), tt.wantStderr)
			// The report is printed before the snapshot is written, so it is there either way.
			assert.True(t, strings.HasPrefix(stdout.String(), "**Baseline:**"), "stdout: %q", stdout.String())
			if tt.want != exitOK {
				return
			}
			f, err := os.Open(tt.out)
			require.NoError(t, err)
			defer f.Close()
			s, err := ParseSnapshot(f)
			require.NoError(t, err)
			assert.Equal(t, CurrentSchemaVersion, s.SchemaVersion)
			// The network metadata comes from the captured protocol-29 responses: getNetwork's
			// protocolVersion, the ledger of the getLedgerEntries response, and its limits.
			assert.Equal(t, 29, s.ProtocolVersion)
			assert.Equal(t, int64(6372492), s.CapsLedger)
			assert.Equal(t, map[string]int64{
				"cpu_instructions": 400_000_000,
				"read_bytes":       200_000,
				"write_bytes":      132_096,
				"read_entries":     400,
				"write_entries":    200,
			}, s.NetworkLimits)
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

// TestRunInterrupted checks that a cancelled context stops an in-flight simulation and exits 2.
func TestRunInterrupted(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version": "2.0", "functions": []}`), 0o644))
	fixture := filepath.Join(dir, "fixture.json")
	require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}]`), 0o644))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "simulateTransaction":
			close(started)
			cancel()
			<-r.Context().Done()
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := run(ctx, []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "Run interrupted (context cancelled).")
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestRunOutputReportJSON(t *testing.T) {
	dir := t.TempDir()
	v1 := filepath.Join("testdata", "counter", "snapshot_v1.json")
	v2 := filepath.Join("testdata", "counter", "snapshot_v2.json")
	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	// A baseline with an extra function and a new snapshot with an added one, to check null rows.
	baseWithGone := filepath.Join(dir, "base_gone.json")
	require.NoError(t, os.WriteFile(baseWithGone, []byte(`{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-10-27T14:07:42Z", "functions": [
		{"name": "bump", "cpu_instructions": 291573, "read_bytes": 0, "write_bytes": 80, "read_entries": 3, "write_entries": 1},
		{"name": "gone", "cpu_instructions": 1000, "read_bytes": 0, "write_bytes": 0, "read_entries": 1, "write_entries": 0}
	]}`), 0o644))
	newWithAdded := filepath.Join(dir, "new_added.json")
	require.NoError(t, os.WriteFile(newWithAdded, []byte(`{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-10-27T14:07:44Z", "functions": [
		{"name": "bump", "cpu_instructions": 449005, "read_bytes": 0, "write_bytes": 380, "read_entries": 6, "write_entries": 4},
		{"name": "added", "cpu_instructions": 1000, "read_bytes": 0, "write_bytes": 0, "read_entries": 1, "write_entries": 0}
	]}`), 0o644))

	tests := []struct {
		name       string
		args       []string
		want       int
		wantStderr string
		check      func(t *testing.T, r Report)
	}{
		{
			name: "v1 to v2 with caps",
			args: []string{"--baseline", v1, "--new", v2, "--rpc-url", rpc.URL},
			want: exitRegression,
			check: func(t *testing.T, r Report) {
				assert.Equal(t, "1.0", r.SchemaVersion)
				assert.Equal(t, "testnet", r.Network)
				assert.Equal(t, 29, r.ProtocolVersion)
				assert.Equal(t, int64(6372492), r.CapsLedger)
				_, err := time.Parse(time.RFC3339, r.GeneratedAt)
				require.NoError(t, err)
				require.Len(t, r.Rows, 5)
				cpu := r.Rows[0]
				assert.Equal(t, "bump", cpu.Function)
				assert.Equal(t, "CPUInstructions", cpu.Metric)
				require.NotNil(t, cpu.Baseline)
				assert.Equal(t, int64(291573), *cpu.Baseline)
				require.NotNil(t, cpu.New)
				assert.Equal(t, int64(449005), *cpu.New)
				require.NotNil(t, cpu.Delta)
				assert.Equal(t, int64(157432), *cpu.Delta)
				require.NotNil(t, cpu.DeltaPct)
				assert.InDelta(t, 53.99, *cpu.DeltaPct, 0.01)
				require.NotNil(t, cpu.CapPct)
				assert.InDelta(t, 0.11225125, *cpu.CapPct, 1e-9)
				assert.True(t, cpu.Regression)
				assert.False(t, cpu.CapWarning)
				assert.False(t, cpu.Unavailable)
				assert.False(t, cpu.Added)
				assert.False(t, cpu.Removed)
			},
		},
		{
			name: "offline run has no caps",
			args: []string{"--baseline", v1, "--new", v2, "--cap-warning-pct", "0", "--rpc-url", "http://127.0.0.1:9"},
			want: exitRegression,
			check: func(t *testing.T, r Report) {
				assert.Equal(t, 0, r.ProtocolVersion)
				assert.Equal(t, int64(0), r.CapsLedger)
				require.Len(t, r.Rows, 5)
				assert.Nil(t, r.Rows[0].CapPct)
				assert.NotNil(t, r.Rows[0].DeltaPct)
			},
		},
		{
			name: "removed and added rows use null",
			args: []string{"--baseline", baseWithGone, "--new", newWithAdded, "--rpc-url", rpc.URL},
			want: exitRegression,
			check: func(t *testing.T, r Report) {
				var removed, added *ReportRow
				for i := range r.Rows {
					if r.Rows[i].Function == "gone" {
						removed = &r.Rows[i]
					}
					if r.Rows[i].Function == "added" && r.Rows[i].Metric == "CPUInstructions" {
						added = &r.Rows[i]
					}
				}
				require.NotNil(t, removed)
				assert.Equal(t, "", removed.Metric)
				assert.True(t, removed.Removed)
				assert.Nil(t, removed.Baseline)
				assert.Nil(t, removed.New)
				assert.Nil(t, removed.Delta)
				assert.Nil(t, removed.DeltaPct)
				assert.Nil(t, removed.CapPct)
				require.NotNil(t, added)
				assert.True(t, added.Added)
				assert.Nil(t, added.Baseline)
				require.NotNil(t, added.New)
				assert.Equal(t, int64(1000), *added.New)
				assert.Nil(t, added.Delta)
				assert.Nil(t, added.DeltaPct)
				require.NotNil(t, added.CapPct)
			},
		},
		{
			name:       "path is a directory",
			args:       []string{"--baseline", v1, "--new", v2, "--rpc-url", rpc.URL, "--output-report-json", dir},
			want:       exitError,
			wantStderr: "Error writing --output-report-json " + dir,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := filepath.Join(dir, strings.ReplaceAll(tt.name, " ", "_")+".json")
			args := append(slices.Clone(tt.args), "--output-report-json", out)
			if tt.name == "path is a directory" {
				args = tt.args
			}
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stderr: %s", stderr.String())
			assert.Contains(t, stderr.String(), tt.wantStderr)
			assert.True(t, strings.Contains(stdout.String(), "| Function | Metric |"), "stdout: %q", stdout.String())
			if tt.want == exitError {
				return
			}
			data, err := os.ReadFile(out)
			require.NoError(t, err)
			var report Report
			require.NoError(t, json.Unmarshal(data, &report))
			tt.check(t, report)
		})
	}
}

func TestRun_StaleBaseline(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, cpu int) string {
		p := filepath.Join(dir, name)
		data := fmt.Sprintf(`{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": %d, "read_bytes": 10, "write_bytes": 10, "memory_bytes": null}, {"name": "g", "cpu_instructions": 1000, "read_bytes": 10, "write_bytes": 10, "memory_bytes": null}]}`, cpu)
		require.NoError(t, os.WriteFile(p, []byte(data), 0o600))
		return p
	}
	base := write("base.json", 1000)
	lower := write("lower.json", 800)
	slight := write("slight.json", 950)
	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
		noStdout   string
		wantStderr string
	}{
		{name: "off by default", args: []string{"--baseline", base, "--new", lower}, want: exitOK, noStdout: "The baseline is generous"},
		{name: "note names the function and the command", args: []string{"--baseline", base, "--new", lower, "--stale-baseline-pct", "10"}, want: exitOK, wantStdout: "The baseline is generous for f: a metric is more than 10% below it, so a later rise up to the baseline would pass unnoticed. Refresh it with (this run does not change any file):\n\n`budget-core --baseline " + base + " --new " + lower + " --output-json " + base + "`\n"},
		{name: "drop within the limit", args: []string{"--baseline", base, "--new", slight, "--stale-baseline-pct", "10"}, want: exitOK, noStdout: "The baseline is generous"},
		{name: "fail on a stale baseline", args: []string{"--baseline", base, "--new", lower, "--stale-baseline-pct", "10", "--fail-on-stale-baseline"}, want: exitRegression, wantStderr: `Failing: the baseline is more than 10% above this run for "f" and --fail-on-stale-baseline is set.`},
		{name: "new functions never count", args: []string{"--new", lower, "--stale-baseline-pct", "10", "--fail-on-stale-baseline"}, want: exitOK, noStdout: "The baseline is generous"},
		{name: "fail flag needs the percentage", args: []string{"--baseline", base, "--new", lower, "--fail-on-stale-baseline"}, want: exitError, wantStderr: "--fail-on-stale-baseline needs --stale-baseline-pct above 0."},
		{name: "negative percentage", args: []string{"--baseline", base, "--new", lower, "--stale-baseline-pct", "-1"}, want: exitError},
		{name: "standard input gives no command", args: []string{"--baseline", base, "--new", "-", "--stale-baseline-pct", "10"}, want: exitOK, wantStdout: "Refresh it by saving this run's snapshot (`--output-json`) over the baseline."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			stdin := strings.NewReader("")
			if slices.Contains(tt.args, "-") {
				data, err := os.ReadFile(lower)
				require.NoError(t, err)
				stdin = strings.NewReader(string(data))
			}
			args := append([]string{"--cap-warning-pct", "0"}, tt.args...)
			got := run(context.Background(), args, stdin, &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stderr: %s", stderr.String())
			if tt.wantStdout != "" {
				assert.Contains(t, stdout.String(), tt.wantStdout)
			}
			if tt.noStdout != "" {
				assert.NotContains(t, stdout.String(), tt.noStdout)
			}
			if tt.wantStderr != "" {
				assert.Contains(t, stderr.String(), tt.wantStderr)
			}
		})
	}
}

// TestOutputJSONKeepsTheInputSchemaVersion checks that --new with --output-json copies a snapshot
// without re-tagging it: a 2.0 file stays 2.0 and gains no network metadata nobody measured.
func TestOutputJSONKeepsTheInputSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.json")
	require.NoError(t, os.WriteFile(in, []byte(`{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-08-06T12:00:00Z", "commit_sha": "abc", "functions": [{"name": "f", "fixture_id": "t", "cpu_instructions": 1000, "read_bytes": 10, "write_bytes": 5}]}`), 0o644))
	out := filepath.Join(dir, "out.json")

	var stdout, stderr bytes.Buffer
	got := run(context.Background(), []string{"--baseline", in, "--new", in, "--cap-warning-pct", "0", "--output-json", out}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, got, "stderr: %s", stderr.String())

	raw, err := os.ReadFile(out)
	require.NoError(t, err)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.JSONEq(t, `"2.0"`, string(doc["schema_version"]))
	for _, field := range []string{"protocol_version", "caps_ledger", "network_limits"} {
		assert.NotContains(t, doc, field, "a copied 2.0 snapshot must not gain %s", field)
	}
}
