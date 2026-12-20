package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dryRunRPC answers caps lookups like paddingRPC and counts every method. A dry run may read
// caps, but it must never call simulateTransaction or sendTransaction.
func dryRunRPC(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	pad := paddingRPC(t, 1000, 50_000)
	t.Cleanup(pad.Close)
	var n atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.Unmarshal(raw, &req))
		assert.NotEqual(t, "simulateTransaction", req.Method, "dry run must not simulate")
		assert.NotEqual(t, "sendTransaction", req.Method, "dry run must not submit")
		n.Add(1)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		pad.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts, &n
}

func dryRunFiles(t *testing.T) (dir, base, fixture string) {
	t.Helper()
	dir = t.TempDir()
	base = writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture = writeFile(t, dir, "fixture.json", `[
		{"name": "balance_check", "fixture_id": "a", "xdr": "AAAA"},
		{"name": "transfer_to_contract", "fixture_id": "b", "xdr": "BBBB"}
	]`)
	return dir, base, fixture
}

func TestRunDryRunPrintsPlanWithoutSimulation(t *testing.T) {
	dir, base, fixture := dryRunFiles(t)

	t.Run("valid fixture setup", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Greater(t, requests.Load(), int64(0), "caps are read, nothing is simulated")
		assert.Empty(t, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "# Dry run")
		assert.Contains(t, out, "No simulation or transaction was sent.")
		assert.Contains(t, out, "- RPC: "+ts.URL)
		assert.Contains(t, out, "- Network: testnet")
		assert.Contains(t, out, "- Calls: 2 (\"balance_check\", \"transfer_to_contract\")")
		assert.Contains(t, out, "- Execution: off (--execute not set)")
		assert.Contains(t, out, "--max-delta-pct: 10")
		assert.Contains(t, out, "--cap-warning-pct: 80")
		assert.Contains(t, out, "--max-cpu-increase: 0")
		assert.Contains(t, out, "Files that would be written: none")
	})

	t.Run("output file is listed but not written", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		outPath := dir + "/would-be.json"
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run", "--output-json", outPath}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Greater(t, requests.Load(), int64(0))
		assert.Contains(t, stdout.String(), "- Files that would be written: "+outPath+" (not written in a dry run)")
		_, err := os.Stat(outPath)
		assert.True(t, os.IsNotExist(err), "dry run must not write the output file")
	})

	t.Run("thresholds in force are listed", func(t *testing.T) {
		ts, _ := dryRunRPC(t)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run",
			"--max-delta-pct", "2.5", "--max-cpu-increase", "123", "--max-write-entries-increase", "4",
			"--cap-warning-pct", "70", "--fail-on-cap-warning"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		for _, want := range []string{"--max-delta-pct: 2.5", "--max-cpu-increase: 123", "--max-write-entries-increase: 4", "--cap-warning-pct: 70", "--fail-on-cap-warning: true"} {
			assert.Contains(t, stdout.String(), want)
		}
	})

	t.Run("RPC URL is redacted", func(t *testing.T) {
		ts, _ := dryRunRPC(t)
		var stdout, stderr strings.Builder
		secretURL := strings.Replace(ts.URL, "http://", "http://user:pass@", 1) + "/SECRET-PATH?token=SECRET-QUERY"
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", secretURL, "--dry-run"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Contains(t, stdout.String(), "- RPC: "+ts.URL)
		assert.NotContains(t, stdout.String()+stderr.String(), "SECRET-PATH")
		assert.NotContains(t, stdout.String()+stderr.String(), "SECRET-QUERY")
		assert.NotContains(t, stdout.String()+stderr.String(), "pass")
	})

	t.Run("new snapshot setup makes no RPC calls", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		same := writeFile(t, dir, "same.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1, "read_bytes": 1, "write_bytes": 0, "read_entries": 0, "write_entries": 0}]}`)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--new", same, "--rpc-url", ts.URL, "--dry-run", "--cap-warning-pct", "0", "--output-json", dir + "/never.json"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Equal(t, int64(0), requests.Load(), "offline --new dry run makes no RPC call")
		assert.Contains(t, stdout.String(), "New snapshot: "+same)
		assert.Contains(t, stdout.String(), "Calls: 0")
		assert.Contains(t, stdout.String(), "Files that would be written: "+dir+"/never.json")
		_, err := os.Stat(dir + "/never.json")
		assert.True(t, os.IsNotExist(err))
	})
}

func TestRunDryRunRejectsBadInputs(t *testing.T) {
	dir, base, _ := dryRunFiles(t)
	badFixture := writeFile(t, dir, "bad-fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "AAAA"}`)
	dupFixture := writeFile(t, dir, "dup-fixture.json", `[{"name": "f", "fixture_id": "a", "xdr": "AAAA"}, {"name": "f", "fixture_id": "b", "xdr": "BBBB"}]`)
	noXDR := writeFile(t, dir, "no-xdr.json", `[{"name": "f", "fixture_id": "t"}]`)
	badSnapshot := writeFile(t, dir, "bad-snapshot.json", `{"schema_version": "3.0", "functions": []}`)

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "malformed fixture is caught locally", args: []string{"--fixture", badFixture}, wantErr: "Error decoding fixture JSON"},
		{name: "duplicate fixture name", args: []string{"--fixture", dupFixture}, wantErr: `Fixture has more than one entry named "f"`},
		{name: "missing fixture xdr", args: []string{"--fixture", noXDR}, wantErr: `Fixture entry "f": give either "xdr" or`},
		{name: "missing fixture file", args: []string{"--fixture", dir + "/missing.json"}, wantErr: "Error opening fixture"},
		{name: "unsupported baseline schema", args: []string{"--baseline", badSnapshot, "--new", base}, wantErr: "unsupported snapshot schema_version"},
		{name: "missing baseline file", args: []string{"--baseline", dir + "/missing.json", "--new", base}, wantErr: "Error opening baseline"},
		{name: "invalid RPC URL", args: []string{"--fixture", writeFile(t, dir, "ok.json", `[{"name":"f","fixture_id":"t","xdr":"AAAA"}]`), "--rpc-url", "ftp://rpc.example/SECRET"}, wantErr: "--rpc-url must be an absolute http(s) URL"},
		{name: "bad threshold still rejected before dry run", args: []string{"--fixture", writeFile(t, dir, "ok2.json", `[{"name":"f","fixture_id":"t","xdr":"AAAA"}]`), "--max-delta-pct", "-1"}, wantErr: "Thresholds must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, requests := dryRunRPC(t)
			var stdout, stderr strings.Builder
			args := append([]string{"--baseline", base, "--rpc-url", ts.URL, "--dry-run"}, tt.args...)
			code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tt.wantErr)
			assert.Equal(t, int64(0), requests.Load(), "invalid dry run makes no RPC call")
			assert.NotContains(t, stderr.String()+stdout.String(), "SECRET")
		})
	}
}

func TestRunDryRunChecksRPC(t *testing.T) {
	_, base, fixture := dryRunFiles(t)

	t.Run("caps failure exits 2 with empty stdout", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		defer ts.Close()
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "Error reading network caps")
	})

	t.Run("execute on the public network is refused", func(t *testing.T) {
		key := keypair.MustRandom()
		t.Setenv(secretKeyEnv, key.Seed())
		validFixture := writeFile(t, t.TempDir(), "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, key)+`"}]`)
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Method string `json:"method"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			switch req.Method {
			case "getLedgerEntries":
				w.Write(capturedFile(t, "getledgerentries_config.json"))
			case "getNetwork":
				w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"` + network.PublicNetworkPassphrase + `","protocolVersion":30}}`))
			default:
				http.Error(w, "unexpected", http.StatusInternalServerError)
			}
		}))
		defer ts.Close()
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", validFixture, "--rpc-url", ts.URL, "--dry-run", "--execute"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "does not run on the public network")
	})
}

func TestRunDryRunExecuteKey(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	key := keypair.MustRandom()
	other := keypair.MustRandom()
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, key)+`"}]`)

	t.Run("matching key is checked without simulating or submitting", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		t.Setenv(secretKeyEnv, key.Seed())
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run", "--execute"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Greater(t, requests.Load(), int64(0), "only caps are read; no simulation or sendTransaction")
		assert.Contains(t, stdout.String(), "- Execution: would submit 1 of 1 call(s)")
		assert.NotContains(t, stdout.String()+stderr.String(), key.Seed())
	})

	t.Run("wrong key is reported before any network call", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		t.Setenv(secretKeyEnv, other.Seed())
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run", "--execute"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Equal(t, int64(0), requests.Load())
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "the fixture's transaction is from "+key.Address())
		assert.Contains(t, stderr.String(), secretKeyEnv+" is the key for "+other.Address())
		assert.NotContains(t, stdout.String()+stderr.String(), key.Seed())
		assert.NotContains(t, stdout.String()+stderr.String(), other.Seed())
	})

	t.Run("missing key is reported", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		t.Setenv(secretKeyEnv, "")
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run", "--execute"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Equal(t, int64(0), requests.Load())
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), secretKeyEnv)
	})

	t.Run("skipped call does not require the key to match", func(t *testing.T) {
		ts, requests := dryRunRPC(t)
		skipped := writeFile(t, dir, "skipped.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, key)+`", "execute": false}]`)
		t.Setenv(secretKeyEnv, other.Seed())
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", skipped, "--rpc-url", ts.URL, "--dry-run", "--execute"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Greater(t, requests.Load(), int64(0))
		assert.Contains(t, stdout.String(), "- Execution: would submit 0 of 1 call(s)")
		assert.Contains(t, stdout.String(), `skipped "transfer"`)
	})

	t.Run("timeout and fee options are shown", func(t *testing.T) {
		ts, _ := dryRunRPC(t)
		t.Setenv(secretKeyEnv, key.Seed())
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--dry-run", "--execute",
			"--execute-timeout", "30s", "--inclusion-fee", "200", "--max-total-fee", "999999"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Contains(t, stdout.String(), "--execute-timeout 30s, --inclusion-fee 200, --max-total-fee 999999")
		assert.Contains(t, stdout.String(), "would submit 1 of 1")
	})
}
