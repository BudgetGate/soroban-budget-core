package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// covRPC answers every method with the next raw body from its script; the last body repeats. A
// method that has no script is a test mistake. It exists to reach error paths that a captured
// response cannot: each body is the shape a real server sends (a JSON-RPC error, an empty
// result, an unknown status), built around the captured responses where there is one.
type covRPC struct {
	t      *testing.T
	mu     sync.Mutex
	script map[string][]string
	calls  map[string]int
}

func newCovRPC(t *testing.T, script map[string][]string) (*covRPC, *httptest.Server) {
	t.Helper()
	f := &covRPC{t: t, script: script, calls: map[string]int{}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		f.mu.Lock()
		defer f.mu.Unlock()
		bodies, ok := f.script[req.Method]
		if !ok {
			t.Errorf("unexpected method %s", req.Method)
			return
		}
		i := min(f.calls[req.Method], len(bodies)-1)
		f.calls[req.Method]++
		_, _ = w.Write([]byte(bodies[i]))
	}))
	t.Cleanup(ts.Close)
	return f, ts
}

func covFile(t *testing.T, name string) string { return string(capturedFile(t, name)) }

// covSim returns the captured execution simulation after edit changed its result object.
func covSim(t *testing.T, edit func(result map[string]any)) string {
	t.Helper()
	var resp map[string]any
	require.NoError(t, json.Unmarshal(capturedFile(t, "simulate_execute_transfer.json"), &resp))
	edit(resp["result"].(map[string]any))
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	return string(b)
}

func covRPCError(code int, msg string) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": code, "message": msg}})
	return string(b)
}

func covStatus(status string) string {
	return `{"jsonrpc":"2.0","id":1,"result":{"status":"` + status + `","hash":"af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb"}}`
}

// TestExecute_ErrorPaths covers what --execute does when the network or the fixture is not what
// the happy path expects. Each case changes one answer; an error means the call could not be
// tried (the run exits 2), never that it is reported as run.
func TestExecute_ErrorPaths(t *testing.T) {
	kp := keypair.MustRandom()
	account := covFile(t, "getledgerentries_account.json")
	pending := covFile(t, "sendtransaction_pending.json")
	success := covFile(t, "gettransaction_success.json")
	// A config setting where the account entry should be: the captured cap response cut to one entry.
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(capturedFile(t, "getledgerentries_config.json"), &cfg))
	result := cfg["result"].(map[string]any)
	result["entries"] = result["entries"].([]any)[:1]
	cfgBody, err := json.Marshal(cfg)
	require.NoError(t, err)
	configEntry := string(cfgBody)

	tests := []struct {
		name     string
		script   map[string][]string // overrides the defaults below
		envelope func(t *testing.T) string
		timeout  time.Duration
		wantErr  string
		wantRan  bool
	}{
		{name: "account lookup fails", script: map[string][]string{"getLedgerEntries": {covRPCError(-32602, "bad keys")}}, wantErr: "rpc returned error: -32602 bad keys"},
		{name: "account does not exist", script: map[string][]string{"getLedgerEntries": {`{"jsonrpc":"2.0","id":1,"result":{"entries":[],"latestLedger":9}}`}}, wantErr: "not found on the network"},
		{name: "entry is not an account", script: map[string][]string{"getLedgerEntries": {configEntry}}, wantErr: "is not an account"},
		{name: "account entry cannot be decoded", script: map[string][]string{"getLedgerEntries": {`{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"AAAA"}],"latestLedger":9}}`}}, wantErr: "failed to decode the account entry"},
		{name: "simulation reports an error", script: map[string][]string{"simulateTransaction": {`{"jsonrpc":"2.0","id":1,"result":{"error":"HostError: Error(Contract, #1)"}}`}}, wantErr: "simulating before execution: simulation failed: HostError"},
		{name: "simulation is a JSON-RPC error", script: map[string][]string{"simulateTransaction": {covRPCError(-32600, "bad transaction")}}, wantErr: "simulating before execution: rpc returned error: -32600"},
		{name: "transactionData cannot be decoded", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) { r["transactionData"] = "AAAA" })}}, wantErr: "failed to decode transactionData XDR"},
		{name: "two results", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) {
			rs := r["results"].([]any)
			r["results"] = append(rs, rs[0])
		})}}, wantErr: "simulation returned 2 results, expected 1"},
		{name: "no results", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) { r["results"] = []any{} })}}, wantErr: "simulation returned 0 results, expected 1"},
		{name: "auth entry cannot be decoded", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) {
			r["results"].([]any)[0].(map[string]any)["auth"] = []string{"!!"}
		})}}, wantErr: "failed to decode an auth entry"},
		{name: "resource fee is not a number", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) { r["minResourceFee"] = "abc" })}}, wantErr: `invalid minResourceFee "abc"`},
		{name: "resource fee is negative", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) { r["minResourceFee"] = "-5" })}}, wantErr: `invalid minResourceFee "-5"`},
		{name: "resource fee does not fit", script: map[string][]string{"simulateTransaction": {covSim(t, func(r map[string]any) { r["minResourceFee"] = "4294967296" })}}, wantErr: "does not fit in a transaction fee"},
		{name: "submission is a JSON-RPC error", script: map[string][]string{"sendTransaction": {covRPCError(-32603, "internal error")}}, wantErr: "rpc returned error: -32603"},
		{name: "submission status unknown", script: map[string][]string{"sendTransaction": {covStatus("WEIRD")}}, wantErr: `sendTransaction returned status "WEIRD"`},
		{name: "network keeps asking to try again", script: map[string][]string{"sendTransaction": {covStatus("TRY_AGAIN_LATER")}}, timeout: 60 * time.Millisecond, wantErr: "context deadline exceeded"},
		{name: "try again, then accepted", script: map[string][]string{"sendTransaction": {covStatus("TRY_AGAIN_LATER"), pending}}, wantRan: true},
		{name: "duplicate submission is followed", script: map[string][]string{"sendTransaction": {covStatus("DUPLICATE")}}, wantRan: true},
		{name: "result lookup is a JSON-RPC error", script: map[string][]string{"getTransaction": {covRPCError(-32603, "internal error")}}, wantErr: "rpc returned error: -32603"},
		{name: "transaction status unknown", script: map[string][]string{"getTransaction": {`{"jsonrpc":"2.0","id":1,"result":{"status":"WEIRD"}}`}}, wantErr: `ended with status "WEIRD"`},
		{name: "fixture is not a v1 envelope", envelope: func(t *testing.T) string {
			b64, err := xdr.MarshalBase64(xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTxV0, V0: &xdr.TransactionV0Envelope{}})
			require.NoError(t, err)
			return b64
		}, wantErr: "not a v1 transaction envelope"},
		{name: "fixture has two operations", envelope: func(t *testing.T) string {
			var env xdr.TransactionEnvelope
			require.NoError(t, xdr.SafeUnmarshalBase64(transferEnvelope(t, kp), &env))
			env.V1.Tx.Operations = append(env.V1.Tx.Operations, env.V1.Tx.Operations[0])
			b64, err := xdr.MarshalBase64(env)
			require.NoError(t, err)
			return b64
		}, wantErr: "exactly one InvokeHostFunction operation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := map[string][]string{
				"getLedgerEntries":    {account},
				"simulateTransaction": {covFile(t, "simulate_execute_transfer.json")},
				"sendTransaction":     {pending},
				"getTransaction":      {success},
			}
			for m, b := range tt.script {
				script[m] = b
			}
			f, ts := newCovRPC(t, script)
			e := testExecutor(ts.URL, kp)
			if tt.timeout > 0 {
				e.Timeout = tt.timeout
			}
			envelope := transferEnvelope(t, kp)
			if tt.envelope != nil {
				envelope = tt.envelope(t)
			}

			got, err := e.Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: envelope})
			if tt.wantRan {
				require.NoError(t, err)
				assert.True(t, got.Ran)
				return
			}
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.False(t, got.Ran)
			if strings.Contains(tt.wantErr, "simulat") || strings.Contains(tt.wantErr, "decode") || strings.Contains(tt.wantErr, "minResourceFee") {
				assert.Zero(t, f.calls["sendTransaction"], "nothing is submitted when the call cannot be built")
			}
		})
	}
}

func TestHostErrorAndAuthAddress(t *testing.T) {
	// Events that are not an "error" diagnostic, or cannot be decoded, give no host message.
	assert.Equal(t, "", hostError([]string{"!!", "AAAA"}))
	assert.Equal(t, "", hostError(nil))
	// An auth entry whose address cannot be named still says whose signature is missing.
	assert.Equal(t, "another account", authAddress(xdr.SorobanAuthorizationEntry{}))
}

// TestRun_ExecuteErrorWritesNothing: when a call could not be tried, the run exits 2 and does not
// write the --output-json snapshot, since a caller that saves it as the next baseline must not
// get one from a run that stopped halfway.
func TestRun_ExecuteErrorWritesNothing(t *testing.T) {
	kp := keypair.MustRandom()
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, kp)+`"}]`)
	out := filepath.Join(dir, "new.json")
	t.Setenv(secretKeyEnv, kp.Seed())

	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"), sends: []string{"sendtransaction_error.json"}}
	ts := f.serve()
	defer ts.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--rpc-url", ts.URL, "--fixture", fixture, "--execute", "--output-json", out}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Contains(t, stderr.String(), "Failed to execute transfer: the network rejected the transaction: TxBadSeq")
	assert.Empty(t, stdout.String())
	_, err := os.Stat(out)
	assert.True(t, os.IsNotExist(err), "no snapshot is written after a failed execution")
}
