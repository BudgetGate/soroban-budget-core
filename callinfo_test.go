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

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// capturedSim decodes a captured simulateTransaction response.
func capturedSim(t *testing.T, name string) *SimulateTransactionResponse {
	t.Helper()
	var sim SimulateTransactionResponse
	require.NoError(t, json.Unmarshal(capturedFile(t, name), &sim))
	return &sim
}

func capturedCall(t *testing.T, name, file string) measuredCall {
	t.Helper()
	sim := capturedSim(t, file)
	res, err := ParseTransactionData(sim.Result.TransactionData)
	require.NoError(t, err)
	return measuredCall{Name: name, Cost: FunctionCost{Name: name, WriteBytes: res.WriteBytes, WriteEntries: &res.WriteEntries}, Sim: sim}
}

func scSym(s string) xdr.ScVal {
	sym := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}
}

func scStr(s string) xdr.ScVal {
	str := xdr.ScString(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &str}
}

func scContractError(code uint32) xdr.ScVal {
	c := xdr.Uint32(code)
	return xdr.ScVal{Type: xdr.ScValTypeScvError, Error: &xdr.ScError{Type: xdr.ScErrorTypeSceContract, ContractCode: &c}}
}

func scVec(vals ...xdr.ScVal) xdr.ScVal {
	vec := xdr.ScVec(vals)
	p := &vec
	return xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &p}
}

func scMap(k, v xdr.ScVal) xdr.ScVal {
	m := xdr.ScMap{{Key: k, Val: v}}
	p := &m
	return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &p}
}

func b64(t *testing.T, v any) string {
	t.Helper()
	s, err := xdr.MarshalBase64(v)
	require.NoError(t, err)
	return s
}

func simReturning(xdrValue string) *SimulateTransactionResponse {
	var sim SimulateTransactionResponse
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"result":{"results":[{"xdr":%q}]}}`, xdrValue)), &sim); err != nil {
		panic(err)
	}
	return &sim
}

func TestFormatScVal(t *testing.T) {
	raw := xdr.ScBytes{0xde, 0xad}
	at := xdr.TimePoint(0)
	code := xdr.ScErrorCodeScecExceededLimit
	var nilVec *xdr.ScVec
	var nilMap *xdr.ScMap
	tests := []struct {
		name string
		val  xdr.ScVal
		want string
	}{
		{"void", xdr.ScVal{Type: xdr.ScValTypeScvVoid}, "void"},
		{"symbol", scSym("ok"), "ok"},
		{"string is quoted and escaped", scStr("a\n\x1b[31m"), `"a\n\x1b[31m"`},
		{"control characters in a symbol", scSym("a\n\u202eb"), `a\n\u202eb`},
		{"bytes", xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &raw}, "0xdead"},
		{"timepoint", xdr.ScVal{Type: xdr.ScValTypeScvTimepoint, Timepoint: &at}, "1970-01-01T00:00:00Z"},
		{"contract error", scContractError(3), "Error(Contract, #3)"},
		{"host error", xdr.ScVal{Type: xdr.ScValTypeScvError, Error: &xdr.ScError{Type: xdr.ScErrorTypeSceBudget, Code: &code}}, "Error(Budget, ExceededLimit)"},
		{"error without a code", xdr.ScVal{Type: xdr.ScValTypeScvError, Error: &xdr.ScError{Type: xdr.ScErrorTypeSceBudget}}, "Error(Budget)"},
		{"nested", scVec(scSym("a"), scMap(scSym("k"), scStr("v"))), `[a, {k: "v"}]`},
		{"nil vector", xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &nilVec}, "[]"},
		{"nil map", xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &nilMap}, "{}"},
		{"instance key", xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance}, "contract instance"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, formatScVal(tt.val)) })
	}
}

func TestFormatCallResults(t *testing.T) {
	row := func(sim *SimulateTransactionResponse) string {
		out := FormatCallResults([]measuredCall{{Name: "f|g", Sim: sim}})
		lines := strings.Split(strings.TrimSpace(out), "\n")
		return lines[len(lines)-1]
	}
	assert.Equal(t, `| f\|g | 100000000000 |`, row(capturedSim(t, "simulate_balance_check.json")))
	assert.Equal(t, `| f\|g | void |`, row(capturedSim(t, "simulate_transfer_to_contract.json")))
	assert.Equal(t, `| f\|g | ⚠️ ERROR RETURNED: Error(Contract, <span>#</span>3) |`, row(simReturning(b64(t, scContractError(3)))))
	assert.Equal(t, `| f\|g | ⚠️ CONTAINS AN ERROR: \[a, Error(Contract, <span>#</span>3)\] |`, row(simReturning(b64(t, scVec(scSym("a"), scContractError(3))))))
	assert.Contains(t, row(simReturning(b64(t, scMap(scSym("k"), scContractError(3))))), "CONTAINS AN ERROR")
	assert.Equal(t, `| f\|g | ➖ the value could not be decoded |`, row(simReturning("AAAA")))
	assert.Equal(t, `| f\|g | ➖ the server returned no value |`, row(&SimulateTransactionResponse{}))

	assert.Equal(t, `| f\|g | "&lt;img&gt; \|\\n" |`, row(simReturning(b64(t, scStr("<img> |\n")))))

	long := row(simReturning(b64(t, scStr(strings.Repeat("x", 5000)))))
	assert.Contains(t, long, "…")
	assert.Less(t, len(long), 300)
	// An error is still visible when the part of the value that holds it is cut off.
	assert.Contains(t, row(simReturning(b64(t, scVec(scStr(strings.Repeat("x", 5000)), scContractError(3))))), "CONTAINS AN ERROR")
}

func TestFormatStateChanges_Captured(t *testing.T) {
	calls := []measuredCall{
		capturedCall(t, "balance_check", "simulate_balance_check.json"),
		capturedCall(t, "transfer", "simulate_transfer_to_contract.json"),
		capturedCall(t, "bump", "simulate_bump_created.json"),
	}
	out := FormatStateChanges(calls)
	assert.Contains(t, out, "| balance_check | none | — | — | — |\n")
	assert.Contains(t, out, "| transfer | updated | account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ | 144 | 144 |\n")
	assert.Contains(t, out, `| transfer | updated | persistent data \[Balance, CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC\] of CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC | 224 | 224 |`)
	assert.Contains(t, out, "| bump | created | persistent data COUNT of CBR2MOOCLBJ74INLLKNZPB5GRKA2SPHX5G3O4CHZIGVPTZZ633KIVC2Z | — | 80 |\n")
	assert.NotContains(t, out, "not reported")

	// The sizes are the ones the network charges: written entries add up to the declared write bytes.
	for _, c := range calls[1:] {
		var sum int64
		for _, ch := range c.Sim.Result.StateChanges {
			var n int64
			_, err := fmt.Sscan(entrySize(ch.After), &n)
			require.NoError(t, err)
			sum += n
		}
		assert.Equal(t, c.Cost.WriteBytes, sum, c.Name)
	}
}

func TestFormatStateChanges_Edges(t *testing.T) {
	t.Run("deleted", func(t *testing.T) {
		c := capturedCall(t, "f", "simulate_transfer_to_contract.json")
		c.Sim.Result.StateChanges = c.Sim.Result.StateChanges[:1]
		c.Sim.Result.StateChanges[0].Type, c.Sim.Result.StateChanges[0].After = "deleted", nil
		assert.Contains(t, FormatStateChanges([]measuredCall{c}), "| f | deleted | account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ | 144 | — |\n")
	})
	t.Run("a server without state changes", func(t *testing.T) {
		c := capturedCall(t, "f", "simulate_transfer_to_contract.json")
		c.Sim.Result.StateChanges = nil
		out := FormatStateChanges([]measuredCall{c})
		assert.Contains(t, out, "| f | not reported | — | — | — |\n")
		assert.Contains(t, out, "The server may not support them.")
	})
	t.Run("undecodable", func(t *testing.T) {
		bad, worse := "AAAA", "%%"
		c := measuredCall{Name: "f", Sim: &SimulateTransactionResponse{}}
		c.Sim.Result.StateChanges = []stateChange{{Type: "a|b", Key: "AAAA", Before: &bad, After: &worse}}
		assert.Contains(t, FormatStateChanges([]measuredCall{c}), `| f | a\|b | (the key could not be decoded) | ? | ? |`)
	})
	t.Run("many", func(t *testing.T) {
		c := measuredCall{Name: "f", Sim: &SimulateTransactionResponse{}}
		c.Sim.Result.StateChanges = make([]stateChange, maxStateChanges+3)
		out := FormatStateChanges([]measuredCall{c})
		assert.Contains(t, out, "| f | … | 3 more entries not shown | — | — |")
		assert.Equal(t, maxStateChanges, strings.Count(out, "could not be decoded"))
	})
}

func TestFormatLedgerKey(t *testing.T) {
	account := xdr.MustAddress("GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	contract := xdr.ContractId{1}
	pool := xdr.PoolId{2}
	tests := []struct {
		name string
		key  xdr.LedgerKey
		want string
	}{
		{"temporary data", xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractData, ContractData: &xdr.LedgerKeyContractData{
			Contract: xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract}, Key: scSym("K"), Durability: xdr.ContractDataDurabilityTemporary}}, "temporary data K of C"},
		{"code", xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode, ContractCode: &xdr.LedgerKeyContractCode{Hash: xdr.Hash{0xab}}}, "contract code ab00"},
		{"ttl", xdr.LedgerKey{Type: xdr.LedgerEntryTypeTtl, Ttl: &xdr.LedgerKeyTtl{KeyHash: xdr.Hash{0xcd}}}, "ttl of cd00"},
		{"trustline", xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline, TrustLine: &xdr.LedgerKeyTrustLine{AccountId: account, Asset: xdr.MustNewCreditAsset("USD", account.Address()).ToTrustLineAsset()}}, "trustline USD:GAUC"},
		{"pool share", xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline, TrustLine: &xdr.LedgerKeyTrustLine{AccountId: account, Asset: xdr.TrustLineAsset{Type: xdr.AssetTypeAssetTypePoolShare, LiquidityPoolId: &pool}}}, "trustline pool share L"},
		{"another type", xdr.LedgerKey{Type: xdr.LedgerEntryTypeData, Data: &xdr.LedgerKeyData{AccountId: account, DataName: "x"}}, "Data "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.True(t, strings.HasPrefix(formatLedgerKey(b64(t, tt.key)), tt.want), formatLedgerKey(b64(t, tt.key)))
		})
	}
}

func TestWriteDiagnostics(t *testing.T) {
	events := capturedSim(t, "simulate_failed_transfer.json").Result.Events
	require.Len(t, events, 2)
	show := func(events []string) string {
		var b strings.Builder
		writeDiagnostics(&b, fmt.Errorf("wrapped: %w", &simulationError{Message: "m", Events: events}))
		return b.String()
	}

	out := show(events)
	assert.Contains(t, out, "  1. fn_call, CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC, transfer: [GAUCRY35")
	assert.Contains(t, out, `  2. [CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC] error, Error(Contract, #10): ["resulting balance is not within the allowed range", 10000000, -999900000000000, 9223372036854775807]`)

	out = show([]string{"not xdr", events[1]})
	assert.Contains(t, out, "  2. [CDLZ")
	assert.Contains(t, out, "(1 events could not be decoded and were skipped)")

	many := append(make([]string, 0), events[0])
	for range maxDiagnosticEvents + 4 {
		many = append(many, events[1])
	}
	out = show(many)
	assert.Contains(t, out, "(5 earlier events not shown)")
	assert.Contains(t, out, "  25. ")
	assert.NotContains(t, out, "fn_call")

	long := xdr.DiagnosticEvent{Event: xdr.ContractEvent{Type: xdr.ContractEventTypeDiagnostic, Body: xdr.ContractEventBody{V0: &xdr.ContractEventV0{
		Topics: []xdr.ScVal{scSym("log")}, Data: scStr(strings.Repeat("x", 1000))}}}}
	assert.Contains(t, show([]string{b64(t, long)}), "characters cut)")

	assert.Empty(t, show(nil))
	var b strings.Builder
	writeDiagnostics(&b, assert.AnError)
	assert.Empty(t, b.String())
}

// callRPC answers by the fixture's transaction: "OK" is a transfer that can be measured, "FAIL" the
// captured contract failure, "PROXY" an HTTP error, and "DOWN" breaks every request from then on.
func callRPC(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	down, seen := false, []string{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Transaction    string `json:"transaction"`
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		down = down || req.Params.Transaction == "DOWN"
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch req.Method {
		case "getLedgerEntries":
			_, _ = w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			_, _ = w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			_, _ = w.Write(capturedFile(t, "getversioninfo_testnet.json"))
		case "simulateTransaction":
			seen = append(seen, req.Params.Transaction)
			switch req.Params.Transaction {
			case "FAIL":
				_, _ = w.Write(capturedFile(t, "simulate_failed_transfer.json"))
			case "PROXY":
				w.WriteHeader(http.StatusInternalServerError)
			default:
				var resp map[string]any
				assert.NoError(t, json.Unmarshal(capturedFile(t, "simulate_transfer_to_contract.json"), &resp))
				result := resp["result"].(map[string]any)
				var data xdr.SorobanTransactionData
				assert.NoError(t, xdr.SafeUnmarshalBase64(result["transactionData"].(string), &data))
				data.Resources.Instructions = xdr.Uint32(218_663 + req.Params.ResourceConfig.InstructionLeeway)
				result["transactionData"] = b64(t, data)
				assert.NoError(t, json.NewEncoder(w).Encode(resp))
			}
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &seen
}

func TestRun_KeepGoing(t *testing.T) {
	entry := func(name, tx string) string {
		return fmt.Sprintf(`{"name":%q,"fixture_id":%q,"xdr":%q}`, name, "t-"+name, tx)
	}
	const base = `{"schema_version": "2.0", "functions": [{"name": "bad", "cpu_instructions": 1, "read_bytes": 1, "write_bytes": 1, "read_entries": 1, "write_entries": 1}]}`
	start := func(t *testing.T, entries []string, extra ...string) (int, string, string, string, []string) {
		t.Helper()
		dir := t.TempDir()
		ts, seen := callRPC(t)
		out := filepath.Join(dir, "out.json")
		args := append([]string{"--baseline", writeFile(t, dir, "base.json", base), "--fixture", writeFile(t, dir, "f.json", "["+strings.Join(entries, ",")+"]"),
			"--rpc-url", ts.URL, "--output-json", out}, extra...)
		var stdout, stderr strings.Builder
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		return code, stdout.String(), stderr.String(), out, *seen
	}
	entries := []string{entry("bad", "FAIL"), entry("good", "OK"), entry("proxied", "PROXY")}

	t.Run("off: stops at the first failure with diagnostics", func(t *testing.T) {
		code, stdout, stderr, out, seen := start(t, entries)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "Failed to measure resources for bad: simulation failed: HostError: Error(Contract, #10)\nDiagnostic events")
		assert.Equal(t, []string{"FAIL"}, seen)
		assert.NoFileExists(t, out)
	})
	t.Run("one good and two failing", func(t *testing.T) {
		code, stdout, stderr, out, _ := start(t, entries, "--keep-going")
		assert.Equal(t, exitError, code)
		assert.Contains(t, stdout, "| good | CPUInstructions | n/a | 218663 |")
		assert.Contains(t, stdout, "| bad | — | n/a | n/a | n/a | n/a | n/a | ❗ NOT MEASURED |")
		assert.Contains(t, stdout, "| proxied | — | n/a | n/a | n/a | n/a | n/a | ❗ NOT MEASURED |")
		assert.NotContains(t, stdout, "REMOVED")
		assert.Contains(t, stderr, "Failing: 2 of 3 calls could not be measured:\n  - bad: simulation failed: HostError: Error(Contract, #10)\n  - proxied: simulateTransaction: rpc returned HTTP 500")
		assert.Contains(t, stderr, "Not writing --output-json")
		assert.NoFileExists(t, out)
	})
	t.Run("nothing is executed after a failure", func(t *testing.T) {
		t.Setenv(secretKeyEnv, keypair.MustRandom().Seed())
		code, stdout, stderr, _, seen := start(t, entries, "--keep-going", "--execute")
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr, "Nothing was executed")
		assert.Contains(t, stdout, "| good | ➖ NOT RUN: not every call could be measured |")
		assert.Len(t, seen, 4)
	})
	t.Run("a dead connection stops the run", func(t *testing.T) {
		code, stdout, stderr, out, seen := start(t, []string{entry("good", "OK"), entry("lost", "DOWN"), entry("a", "OK"), entry("b", "OK")}, "--keep-going")
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "Stopping early")
		assert.Contains(t, stderr, "Failing: 1 of 4 calls could not be measured:")
		assert.Contains(t, stderr, "The run stopped early: 2 more were not tried.")
		assert.Contains(t, stderr, "Not writing --output-json")
		assert.Len(t, seen, 2)
		assert.NoFileExists(t, out)
	})
	t.Run("no failure behaves as without the flag, sections leave the snapshot alone", func(t *testing.T) {
		code, stdout, _, out, _ := start(t, []string{entry("bad", "OK")}, "--keep-going", "--max-delta-pct", "0", "--show-results", "--show-state-changes", "--show-entry-types")
		assert.Equal(t, exitOK, code)
		assert.Contains(t, stdout, "| bad | void |")
		assert.Contains(t, stdout, "| bad | updated | account ")
		assert.Contains(t, stdout, "Footprint entries by type")
		data, err := os.ReadFile(out)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "updated")
		assert.NotContains(t, string(data), "persistent")
	})
}

func TestRun_FixtureOnlyFlags(t *testing.T) {
	var stdout, stderr strings.Builder
	assert.Equal(t, exitError, run(context.Background(), []string{"--baseline", "a", "--new", "b", "--keep-going", "--show-results", "--show-state-changes", "--show-entry-types"}, strings.NewReader(""), &stdout, &stderr))
	assert.Contains(t, stderr.String(), "--keep-going and --show-entry-types and --show-results and --show-state-changes only work with --fixture.")
	assert.Empty(t, stdout.String())
}
