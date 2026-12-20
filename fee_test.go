package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatStroops(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0 stroops (0.0000000 XLM)"},
		{100, "100 stroops (0.0000100 XLM)"},
		{11185, "11185 stroops (0.0011185 XLM)"},
		{10_000_000, "10000000 stroops (1.0000000 XLM)"},
		{4294967295, "4294967295 stroops (429.4967295 XLM)"},
		{9_007_199_254_740_993, "9007199254740993 stroops (900719925.4740993 XLM)"}, // beyond float64's exact range
		{-5, "-5 stroops (-0.0000005 XLM)"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, formatStroops(tt.in))
	}
}

func TestRunFeeFlags(t *testing.T) {
	dir := t.TempDir()
	snap := writeFile(t, dir, "snap.json", `{"schema_version": "2.0", "functions": []}`)
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"inclusion fee without --execute", []string{"--inclusion-fee", "500"}, "only apply with --execute"},
		{"default value given without --execute", []string{"--inclusion-fee", "100"}, "only apply with --execute"},
		{"max total fee without --execute", []string{"--max-total-fee", "1000"}, "only apply with --execute"},
		{"below the network minimum", []string{"--execute", "--inclusion-fee", "99"}, "--inclusion-fee must be between 100"},
		{"zero", []string{"--execute", "--inclusion-fee", "0"}, "--inclusion-fee must be between 100"},
		{"negative", []string{"--execute", "--inclusion-fee", "-1"}, "--inclusion-fee must be between 100"},
		{"too large for a transaction fee", []string{"--execute", "--inclusion-fee", "4294967296"}, "and 4294967295 stroops"},
		{"not a number", []string{"--execute", "--inclusion-fee", "1.5"}, "invalid value"},
		{"negative total", []string{"--execute", "--max-total-fee", "-1"}, "--max-total-fee must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := run(context.Background(), append([]string{"--baseline", snap, "--new", snap}, tt.args...), strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tt.wantErr)
		})
	}
}

func TestExecute_InclusionFee(t *testing.T) {
	kp := keypair.MustRandom()
	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
		sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
	ts := f.serve()
	defer ts.Close()

	e := testExecutor(ts.URL, kp)
	e.InclusionFee = 5_000
	got, err := e.Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: transferEnvelope(t, kp)})
	require.NoError(t, err)

	var env xdr.TransactionEnvelope
	require.NoError(t, xdr.SafeUnmarshalBase64(f.sent[0], &env))
	assert.Equal(t, xdr.Uint32(5_000+11_085), env.V1.Tx.Fee, "inclusion fee on top of the simulation's minResourceFee")
	assert.Equal(t, int64(5_000+11_085), got.MaxFee)

	// The charge is read from the captured getTransaction result, not assumed.
	var captured struct {
		Result struct {
			ResultXDR string `json:"resultXdr"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(capturedFile(t, "gettransaction_success.json"), &captured))
	var result xdr.TransactionResult
	require.NoError(t, xdr.SafeUnmarshalBase64(captured.Result.ResultXDR, &result))
	assert.True(t, got.FeeKnown)
	assert.Equal(t, int64(result.FeeCharged), got.FeeCharged)
	assert.Positive(t, got.FeeCharged)
	assert.LessOrEqual(t, got.FeeCharged, got.MaxFee)

	out := FormatExecutions("testnet", "", []ExecResult{got})
	assert.Contains(t, out, fmt.Sprintf("fee charged %s of up to %s offered", formatStroops(got.FeeCharged), formatStroops(got.MaxFee)))
}

func TestExecute_DefaultInclusionFee(t *testing.T) {
	kp := keypair.MustRandom()
	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
		sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
	ts := f.serve()
	defer ts.Close()
	got, err := testExecutor(ts.URL, kp).Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: transferEnvelope(t, kp)})
	require.NoError(t, err)
	assert.Equal(t, int64(100+11_085), got.MaxFee)
}

func TestExecute_MaxTotalFee(t *testing.T) {
	kp := keypair.MustRandom()
	run := func(t *testing.T, limit int64) (first, second ExecResult, f *execRPC) {
		f = &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
			sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
		ts := f.serve()
		t.Cleanup(ts.Close)
		e := testExecutor(ts.URL, kp)
		e.Budget = &feeBudget{Limit: limit}
		var err error
		first, err = e.Execute(context.Background(), FixtureEntry{Name: "one", XDR: transferEnvelope(t, kp)})
		require.NoError(t, err)
		second, err = e.Execute(context.Background(), FixtureEntry{Name: "two", XDR: transferEnvelope(t, kp)})
		require.NoError(t, err)
		return first, second, f
	}

	t.Run("limit below one call", func(t *testing.T) {
		first, second, f := run(t, 11_000)
		assert.Contains(t, first.NotRun, "would take the run past --max-total-fee 11000 stroops")
		assert.Contains(t, second.NotRun, "an earlier call stopped the run at --max-total-fee")
		assert.Empty(t, f.sent, "nothing is submitted past the limit")
	})
	t.Run("limit fits one call but not two", func(t *testing.T) {
		first, second, f := run(t, 15_000)
		assert.True(t, first.Ran)
		assert.Contains(t, second.NotRun, "--max-total-fee 15000 stroops")
		assert.Len(t, f.sent, 1)
	})
	t.Run("no limit", func(t *testing.T) {
		first, second, f := run(t, 0)
		assert.True(t, first.Ran)
		assert.True(t, second.Ran)
		assert.Len(t, f.sent, 2)
	})
}

// accountWithBalance returns the captured account response with a different balance.
func accountWithBalance(t *testing.T, stroops int64) []byte {
	t.Helper()
	var resp map[string]any
	require.NoError(t, json.Unmarshal(capturedFile(t, "getledgerentries_account.json"), &resp))
	entry := resp["result"].(map[string]any)["entries"].([]any)[0].(map[string]any)
	var data xdr.LedgerEntryData
	require.NoError(t, xdr.SafeUnmarshalBase64(entry["xdr"].(string), &data))
	data.Account.Balance = xdr.Int64(stroops)
	b64, err := xdr.MarshalBase64(data)
	require.NoError(t, err)
	entry["xdr"] = b64
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	return b
}

// rejection builds a sendTransaction ERROR response around a result code. The captured
// sendtransaction_error.json holds a different code (txBadSeq), so the XDR is built here.
func rejection(t *testing.T, code xdr.TransactionResultCode) []byte {
	t.Helper()
	b64, err := xdr.MarshalBase64(xdr.TransactionResult{Result: xdr.TransactionResultResult{Code: code}})
	require.NoError(t, err)
	return []byte(`{"jsonrpc":"2.0","id":1,"result":{"status":"ERROR","hash":"00","errorResultXdr":"` + b64 + `"}}`)
}

func TestExecute_FeeProblems(t *testing.T) {
	kp := keypair.MustRandom()
	tests := []struct {
		name         string
		inclusion    int64
		account      []byte
		sendBody     []byte
		timeoutTx    bool
		wantErr      []string
		wantNotInErr string
	}{
		{
			name: "network rejects the fee", inclusion: 100, sendBody: rejection(t, xdr.TransactionResultCodeTxInsufficientFee),
			wantErr: []string{"the network rejected the transaction: TxInsufficientFee", "11185 stroops (0.0011185 XLM)", "raise --inclusion-fee"},
		},
		{
			name: "balance too low, found before submitting", inclusion: 1_000, account: accountWithBalance(t, 5_000),
			wantErr: []string{"holds 5000 stroops (0.0005000 XLM)", "offers up to 12085 stroops (0.0012085 XLM)", "resource fee 11085 + --inclusion-fee 1000", "lower --inclusion-fee"},
		},
		{
			name: "balance too low, rejected by the network", inclusion: 100, sendBody: rejection(t, xdr.TransactionResultCodeTxInsufficientBalance),
			wantErr: []string{"holds ", "offers up to 11185 stroops (0.0011185 XLM)", "needs at least that much"},
		},
		{
			name: "fee too large for a transaction", inclusion: 4294967295, wantErr: []string{"does not fit in a transaction fee (at most 4294967295 stroops)"},
		},
		{
			name: "never applied on a busy network", inclusion: 100, timeoutTx: true, wantErr: []string{"was not applied in time (on a busy network, a higher --inclusion-fee helps)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"), account: tt.account, sendBody: tt.sendBody,
				sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
			if tt.timeoutTx {
				f.gets = []string{"gettransaction_not_found.json"}
			}
			ts := f.serve()
			defer ts.Close()
			e := testExecutor(ts.URL, kp)
			e.InclusionFee = tt.inclusion
			if tt.timeoutTx {
				e.Timeout = 50_000_000 // 50ms
			}
			_, err := e.Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: transferEnvelope(t, kp)})
			require.Error(t, err)
			for _, w := range tt.wantErr {
				assert.ErrorContains(t, err, w)
			}
			if tt.account != nil {
				assert.Empty(t, f.sent, "not submitted")
			}
		})
	}
}
