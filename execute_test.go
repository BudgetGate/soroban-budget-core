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
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// transferEnvelope builds an unsigned-for-execution fixture transaction from kp: transfer of
// 1 XLM on the testnet native-asset contract, the call the captured execute responses came from.
func transferEnvelope(t *testing.T, kp *keypair.Full) string {
	t.Helper()
	raw, err := strkey.Decode(strkey.VersionByteContract, "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC")
	require.NoError(t, err)
	var cid xdr.ContractId
	copy(cid[:], raw)
	contract := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid}
	acct, err := xdr.AddressToAccountId(kp.Address())
	require.NoError(t, err)
	src := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &acct}
	amt := xdr.Int128Parts{Lo: 10_000_000}
	env := xdr.TransactionEnvelope{Type: xdr.EnvelopeTypeEnvelopeTypeTx, V1: &xdr.TransactionV1Envelope{Tx: xdr.Transaction{
		SourceAccount: acct.ToMuxedAccount(),
		Fee:           100,
		SeqNum:        1,
		Cond:          xdr.Preconditions{Type: xdr.PreconditionTypePrecondNone},
		Operations: []xdr.Operation{{Body: xdr.OperationBody{
			Type: xdr.OperationTypeInvokeHostFunction,
			InvokeHostFunctionOp: &xdr.InvokeHostFunctionOp{HostFunction: xdr.HostFunction{
				Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
				InvokeContract: &xdr.InvokeContractArgs{
					ContractAddress: contract,
					FunctionName:    "transfer",
					Args: []xdr.ScVal{
						{Type: xdr.ScValTypeScvAddress, Address: &src},
						{Type: xdr.ScValTypeScvAddress, Address: &contract},
						{Type: xdr.ScValTypeScvI128, I128: &amt},
					},
				},
			}},
		}}},
	}}}
	b64, err := xdr.MarshalBase64(env)
	require.NoError(t, err)
	return b64
}

// execRPC fakes the RPC calls of an execution with captured testnet responses. sends and gets are
// the captured files answered in turn to sendTransaction and getTransaction (the last repeats).
// It also answers the cap lookups and two-leeway measurements like paddingRPC, so run(context.Background(), ) works.
type execRPC struct {
	t        *testing.T
	sim      []byte
	sends    []string
	gets     []string
	network  []byte
	account  []byte // overrides the captured account entry
	sendBody []byte // overrides the captured sendTransaction answers
	mu       sync.Mutex
	nSend    int
	nGet     int
	sent     []string // signed envelopes received by sendTransaction
	simDraft []string // envelopes simulated without a leeway (the execution's simulation)
	wantUA   string   // expected User-Agent; empty means defaultUserAgent()
}

func (f *execRPC) serve() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantUA := f.wantUA
		if wantUA == "" {
			wantUA = defaultUserAgent()
		}
		assert.Equal(f.t, wantUA, r.Header.Get("User-Agent"), "every RPC method must send the same User-Agent")
		var req struct {
			Method string `json:"method"`
			Params struct {
				Keys           []string `json:"keys"`
				Transaction    string   `json:"transaction"`
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		assert.NoError(f.t, json.NewDecoder(r.Body).Decode(&req))
		f.mu.Lock()
		defer f.mu.Unlock()
		pick := func(files []string, n *int) []byte {
			i := min(*n, len(files)-1)
			*n++
			return capturedFile(f.t, files[i])
		}
		switch req.Method {
		case "getLedgerEntries":
			// Account keys start with LedgerEntryType 0; the cap lookup asks for config settings.
			if len(req.Params.Keys) == 1 && strings.HasPrefix(req.Params.Keys[0], "AAAAAAAAAA") {
				if f.account != nil {
					w.Write(f.account)
					return
				}
				w.Write(capturedFile(f.t, "getledgerentries_account.json"))
				return
			}
			w.Write(capturedFile(f.t, "getledgerentries_config.json"))
		case "getVersionInfo":
			w.Write(capturedFile(f.t, "getversioninfo_testnet.json"))
		case "getNetwork":
			if f.network != nil {
				w.Write(f.network)
				return
			}
			w.Write(capturedFile(f.t, "getnetwork.json"))
		case "simulateTransaction":
			if leeway := req.Params.ResourceConfig.InstructionLeeway; leeway > 0 {
				txData, err := xdr.MarshalBase64(xdr.SorobanTransactionData{Resources: xdr.SorobanResources{
					Instructions: xdr.Uint32(218_663 + leeway), DiskReadBytes: 144, WriteBytes: 368,
				}})
				assert.NoError(f.t, err)
				w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"transactionData":"` + txData + `","minResourceFee":"1000","latestLedger":1}}`))
				return
			}
			f.simDraft = append(f.simDraft, req.Params.Transaction)
			w.Write(f.sim)
		case "sendTransaction":
			f.sent = append(f.sent, req.Params.Transaction)
			if f.sendBody != nil {
				w.Write(f.sendBody)
				return
			}
			w.Write(pick(f.sends, &f.nSend))
		case "getTransaction":
			w.Write(pick(f.gets, &f.nGet))
		default:
			f.t.Errorf("unexpected method %s", req.Method)
		}
	}))
}

// simWithAuth returns the captured execution simulation with its auth entries replaced.
func simWithAuth(t *testing.T, entries ...xdr.SorobanAuthorizationEntry) []byte {
	t.Helper()
	var resp map[string]any
	require.NoError(t, json.Unmarshal(capturedFile(t, "simulate_execute_transfer.json"), &resp))
	auth := []string{}
	for _, e := range entries {
		b64, err := xdr.MarshalBase64(e)
		require.NoError(t, err)
		auth = append(auth, b64)
	}
	resp["result"].(map[string]any)["results"].([]any)[0].(map[string]any)["auth"] = auth
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	return b
}

func testExecutor(url string, kp *keypair.Full) Executor {
	return Executor{RPCURL: url, Passphrase: network.TestNetworkPassphrase, Key: kp, PollInterval: time.Millisecond, Timeout: 2 * time.Second}
}

func TestExecute(t *testing.T) {
	kp := keypair.MustRandom()
	other := keypair.MustRandom()
	otherID, err := xdr.AddressToAccountId(other.Address())
	require.NoError(t, err)
	// The captured call's auth entry, switched to another account's address credentials.
	var captured struct {
		Result struct {
			Results []struct {
				Auth []string `json:"auth"`
			} `json:"results"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(capturedFile(t, "simulate_execute_transfer.json"), &captured))
	var addressAuth xdr.SorobanAuthorizationEntry
	require.NoError(t, xdr.SafeUnmarshalBase64(captured.Result.Results[0].Auth[0], &addressAuth))
	addressAuth.Credentials = xdr.SorobanCredentials{
		Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
		Address: &xdr.SorobanAddressCredentials{
			Address:   xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &otherID},
			Signature: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
		},
	}
	sim := capturedFile(t, "simulate_execute_transfer.json")

	tests := []struct {
		name     string
		sim      []byte
		sends    []string
		gets     []string
		envelope string
		want     ExecResult
		wantErr  string
	}{
		{
			name:  "applied",
			sim:   sim,
			sends: []string{"sendtransaction_pending.json"},
			gets:  []string{"gettransaction_not_found.json", "gettransaction_success.json"},
			want: ExecResult{Name: "transfer", Ran: true, Status: "SUCCESS", TxHash: "af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb",
				MaxFee: 11185, FeeCharged: 6276, FeeKnown: true},
		},
		{
			name:  "failed while applying",
			sim:   sim,
			sends: []string{"sendtransaction_pending.json"},
			gets:  []string{"gettransaction_failed.json"},
			want: ExecResult{Name: "transfer", TxHash: "af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb", MaxFee: 11185, FeeCharged: 5728, FeeKnown: true,
				Status: "FAILED", Failure: "ResourceLimitExceeded: Budget(ExceededLimit) operation instructions exceeds amount specified 7840 1000"},
		},
		{
			name:    "rejected on submission",
			sim:     sim,
			sends:   []string{"sendtransaction_error.json"},
			wantErr: "the network rejected the transaction: TxBadSeq",
		},
		{
			name:    "never applied",
			sim:     sim,
			sends:   []string{"sendtransaction_pending.json"},
			gets:    []string{"gettransaction_not_found.json"},
			wantErr: "was not found yet after",
		},
		{
			name: "needs another account's signature",
			sim:  simWithAuth(t, addressAuth),
			want: ExecResult{Name: "transfer", NotRun: "needs a signature from " + other.Address()},
		},
		{
			name:     "fixture from another account",
			sim:      sim,
			envelope: transferEnvelope(t, other),
			wantErr:  "is the key for " + kp.Address(),
		},
		{
			name:     "not a transaction",
			envelope: "AAAA",
			wantErr:  "failed to decode the fixture's transaction",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &execRPC{t: t, sim: tt.sim, sends: tt.sends, gets: tt.gets}
			ts := f.serve()
			defer ts.Close()
			e := testExecutor(ts.URL, kp)
			if tt.name == "never applied" {
				e.Timeout = 50 * time.Millisecond
			}
			envelope := tt.envelope
			if envelope == "" {
				envelope = transferEnvelope(t, kp)
			}

			got, err := e.Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: envelope})
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			// The metrics are covered in metrics_test.go.
			got.ExecutedCPU, got.ExecutedMemory = nil, nil
			assert.Equal(t, tt.want, got)
		})
	}
}

// The submitted transaction is the fixture's call with a fresh sequence number, the simulation's
// resources, auth and fee, time bounds, and a valid signature from the key.
func TestExecute_SubmittedTransaction(t *testing.T) {
	kp := keypair.MustRandom()
	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
		sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
	ts := f.serve()
	defer ts.Close()

	_, err := testExecutor(ts.URL, kp).Execute(context.Background(), FixtureEntry{Name: "transfer", XDR: transferEnvelope(t, kp)})
	require.NoError(t, err)
	require.Len(t, f.sent, 1)
	require.Len(t, f.simDraft, 1)

	var draft xdr.TransactionEnvelope
	require.NoError(t, xdr.SafeUnmarshalBase64(f.simDraft[0], &draft))
	assert.Empty(t, draft.V1.Tx.Operations[0].Body.InvokeHostFunctionOp.Auth, "simulated without auth, so it is recorded")
	assert.Equal(t, int32(0), draft.V1.Tx.Ext.V)

	var env xdr.TransactionEnvelope
	require.NoError(t, xdr.SafeUnmarshalBase64(f.sent[0], &env))
	tx := env.V1.Tx
	// getledgerentries_account.json: an account created at ledger 6,032,956 has sequence 6032956<<32.
	assert.Equal(t, xdr.SequenceNumber(6032956<<32+1), tx.SeqNum)
	assert.Equal(t, xdr.Uint32(100+11085), tx.Fee, "inclusion fee plus the simulation's minResourceFee")
	require.NotNil(t, tx.Ext.SorobanData)
	// The captured simulation's declared instructions, with testnet's default 50,000 pad.
	assert.Equal(t, xdr.Uint32(264269), tx.Ext.SorobanData.Resources.Instructions)
	assert.Len(t, tx.Operations[0].Body.InvokeHostFunctionOp.Auth, 1)
	tb := tx.Cond.TimeBounds
	require.NotNil(t, tb)
	assert.Greater(t, int64(tb.MaxTime), time.Now().Unix())

	hash, err := network.HashTransactionInEnvelope(env, network.TestNetworkPassphrase)
	require.NoError(t, err)
	require.Len(t, env.V1.Signatures, 1)
	assert.NoError(t, kp.Verify(hash[:], env.V1.Signatures[0].Signature))
}

func TestDescribeFailure(t *testing.T) {
	var sent struct {
		Result struct {
			ErrorResultXDR string `json:"errorResultXdr"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(capturedFile(t, "sendtransaction_error.json"), &sent))
	var failed struct {
		Result txStatus `json:"result"`
	}
	require.NoError(t, json.Unmarshal(capturedFile(t, "gettransaction_failed.json"), &failed))

	tests := []struct {
		name   string
		result string
		events []string
		want   string
	}{
		{"op failure with host error", failed.Result.ResultXDR, failed.Result.DiagnosticEventsXDR,
			"ResourceLimitExceeded: Budget(ExceededLimit) operation instructions exceeds amount specified 7840 1000"},
		{"op failure without events", failed.Result.ResultXDR, nil, "ResourceLimitExceeded"},
		{"transaction-level failure", sent.Result.ErrorResultXDR, nil, "TxBadSeq"},
		{"undecodable", "!!", nil, "result could not be decoded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, describeFailure(tt.result, tt.events))
		})
	}
}

func TestLoadSecretKey(t *testing.T) {
	kp := keypair.MustRandom()
	tests := []struct {
		name, value, wantErr string
	}{
		{"valid", kp.Seed(), ""},
		{"surrounding whitespace", " " + kp.Seed() + "\n", ""},
		{"unset", "", "--execute needs the secret key"},
		{"public key instead", kp.Address(), "is not a valid secret key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadSecretKey(func(string) string { return tt.value })
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				if tt.value != "" {
					assert.NotContains(t, err.Error(), tt.value, "never echoes the value")
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, kp.Address(), got.Address())
		})
	}
}

func TestFormatExecutions(t *testing.T) {
	got := FormatExecutions("testnet", "", []ExecResult{
		{Name: "a", Ran: true, Status: "SUCCESS", TxHash: "af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb", MaxFee: 11185, FeeCharged: 6276, FeeKnown: true},
		{Name: "b|c", Failure: "Trapped: Storage(ExceededLimit) | <b>x</b>", TxHash: "620d334be2d168f3", MaxFee: 20000},
		{Name: "d", NotRun: "needs a signature from GABC"},
	})
	assert.Equal(t, "\nExecuted on testnet after measuring, in the report order:\n\n"+
		"**1 failed · 1 not run · 1 ran** (3 calls)\n\n"+
		"| Function | Execution | Executed CPU | vs Simulated CPU | Memory (bytes) |\n"+
		"|----------|-----------|--------------|------------------|----------------|\n"+
		"| b\\|c | ❌ FAILED: Trapped: Storage(ExceededLimit) \\| &lt;b&gt;x&lt;/b&gt; (tx `620d334be2d1`), fee offered up to 20000 stroops (0.0020000 XLM) | not reported | – | not reported |\n"+
		"| d | ➖ NOT RUN: needs a signature from GABC | – | – | – |\n"+
		"\n<details>\n<summary>Ran (1 call)</summary>\n\n"+
		"| Function | Execution | Executed CPU | vs Simulated CPU | Memory (bytes) |\n"+
		"|----------|-----------|--------------|------------------|----------------|\n"+
		"| a | ✅ RAN: SUCCESS (tx [`af658c97db23`](https://stellar.expert/explorer/testnet/tx/af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb)), fee charged 6276 stroops (0.0006276 XLM) of up to 11185 stroops (0.0011185 XLM) offered | not reported | – | not reported |\n"+
		"\n</details>\n"+
		"\nA call that simulates but fails when it runs usually has a footprint or resource estimate that is wrong for the ledger state it runs on.\n", got)

	assert.NotContains(t, FormatExecutions("testnet", "", []ExecResult{{Name: "a", Ran: true, TxHash: "ab"}}), "simulates but fails")
	assert.Contains(t, FormatExecutions("testnet", "", []ExecResult{{Name: "a", Ran: true, TxHash: "`x`"}}), "(tx `?`)")
}

func TestRunExecute(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, kp)+`"}]`)
	pubnet := []byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"` + network.PublicNetworkPassphrase + `","protocolVersion":30}}`)

	tests := []struct {
		name     string
		args     []string
		key      string
		gets     []string
		network  []byte
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{name: "ran", args: []string{"--fixture", fixture}, key: kp.Seed(), gets: []string{"gettransaction_success.json"},
			wantCode: exitOK, wantOut: "| transfer | ✅ RAN: SUCCESS (tx [`af658c97db23`](https://stellar.expert/explorer/testnet/tx/af658c97"},
		{name: "failed", args: []string{"--fixture", fixture}, key: kp.Seed(), gets: []string{"gettransaction_failed.json"},
			wantCode: exitRegression, wantOut: "| transfer | ❌ FAILED: ResourceLimitExceeded", wantErr: "a fixture call failed when executed"},
		{name: "needs --fixture", args: []string{"--new", base}, key: kp.Seed(), wantCode: exitError, wantErr: "--execute needs --fixture"},
		{name: "no key", args: []string{"--fixture", fixture}, wantCode: exitError, wantErr: "BUDGET_GATE_SECRET_KEY"},
		{name: "public network", args: []string{"--fixture", fixture}, key: kp.Seed(), network: pubnet, wantCode: exitError, wantErr: "does not run on the public network"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(secretKeyEnv, tt.key)
			f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
				sends: []string{"sendtransaction_pending.json"}, gets: tt.gets, network: tt.network}
			ts := f.serve()
			defer ts.Close()

			var stdout, stderr strings.Builder
			args := append([]string{"--baseline", base, "--rpc-url", ts.URL, "--execute"}, tt.args...)
			code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.wantCode, code, stderr.String())
			if tt.wantOut != "" {
				assert.Contains(t, stdout.String(), tt.wantOut)
			}
			if tt.wantErr != "" {
				assert.Contains(t, stderr.String(), tt.wantErr)
			}
			if code == exitError {
				assert.Empty(t, stdout.String())
				assert.Empty(t, f.sent, "nothing submitted")
			}
			assert.NotContains(t, stderr.String()+stdout.String(), kp.Seed())
		})
	}
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	return p
}
