package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// legacyCostRPC answers simulations like an older RPC that still reports a cost field with the
// given memBytes, with the captured cap responses for everything else.
func legacyCostRPC(t *testing.T, memBytes string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			_, _ = w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			_, _ = w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.Write(capturedFile(t, "getversioninfo_testnet.json"))
		case "simulateTransaction":
			txData, err := xdr.MarshalBase64(xdr.SorobanTransactionData{Resources: xdr.SorobanResources{
				Instructions: xdr.Uint32(5_000 + req.Params.ResourceConfig.InstructionLeeway), DiskReadBytes: 10, WriteBytes: 20,
			}})
			assert.NoError(t, err)
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"100","latestLedger":7,"cost":{"cpuInsns":"1","memBytes":%q}}}`, txData, memBytes)
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

// TestRun_LegacyMemoryBytes covers the optional memory figure: an RPC that reports it gets it
// recorded in the snapshot, and one that reports garbage fails the run instead of recording it.
func TestRun_LegacyMemoryBytes(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "`+validFixtureXDR(t)+`"}]`)

	t.Run("recorded", func(t *testing.T) {
		ts := legacyCostRPC(t, "2048")
		out := filepath.Join(dir, "legacy.json")
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--output-json", out}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		data, err := os.ReadFile(out)
		require.NoError(t, err)
		s, err := ParseSnapshot(strings.NewReader(string(data)))
		require.NoError(t, err)
		require.Len(t, s.Functions, 1)
		require.NotNil(t, s.Functions[0].MemoryBytes)
		assert.Equal(t, int64(2048), *s.Functions[0].MemoryBytes)
		assert.Equal(t, int64(5000), s.Functions[0].CPUInstructions)
	})
	t.Run("not a number", func(t *testing.T) {
		ts := legacyCostRPC(t, "lots")
		out := filepath.Join(dir, "bad.json")
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--output-json", out}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "Invalid memBytes for f")
		assert.Empty(t, stdout.String())
		_, err := os.Stat(out)
		assert.True(t, os.IsNotExist(err), "no snapshot is written")
	})
}

func TestRun_NegativePercentThresholds(t *testing.T) {
	dir := t.TempDir()
	snap := writeFile(t, dir, "snap.json", `{"schema_version": "2.0", "functions": []}`)
	for _, flag := range []string{"--max-delta-pct", "--cap-warning-pct"} {
		t.Run(flag, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := run(context.Background(), []string{"--baseline", snap, "--new", snap, flag, "-1"}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Contains(t, stderr.String(), "Thresholds must not be negative.")
			assert.Empty(t, stdout.String())
		})
	}
}
