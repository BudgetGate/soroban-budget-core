package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// capturedTTLEntry returns the key, XDR and live-until ledger of one entry in the captured
// getledgerentries_ttl.json response.
func capturedTTLEntry(t *testing.T, index int) (xdr.LedgerKey, string, int64) {
	t.Helper()
	var resp struct {
		Result struct {
			Entries []struct {
				Key  string `json:"key"`
				XDR  string `json:"xdr"`
				Live int64  `json:"liveUntilLedgerSeq"`
			} `json:"entries"`
			LatestLedger int64 `json:"latestLedger"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(capturedFile(t, "getledgerentries_ttl.json"), &resp))
	require.Greater(t, len(resp.Result.Entries), index)
	var key xdr.LedgerKey
	require.NoError(t, xdr.SafeUnmarshalBase64(resp.Result.Entries[index].Key, &key))
	return key, resp.Result.Entries[index].XDR, resp.Result.Entries[index].Live
}

func encodedLedgerKey(t *testing.T, key xdr.LedgerKey) string {
	t.Helper()
	b64, err := xdr.MarshalBase64(key)
	require.NoError(t, err)
	return b64
}

func TestFetchLedgerEntryTTLs(t *testing.T) {
	key, _, _ := capturedTTLEntry(t, 0)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Keys []string `json:"keys"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "getLedgerEntries", req.Method)
		assert.Equal(t, []string{encodedLedgerKey(t, key)}, req.Params.Keys)
		w.Write(capturedFile(t, "getledgerentries_ttl.json"))
	}))
	defer ts.Close()

	// The captured response has three entries, so only the one matching the requested key is
	// reported; the capture's values are real testnet values.
	report, err := FetchLedgerEntryTTLs(context.Background(), ts.URL, []xdr.LedgerKey{key})
	require.NoError(t, err)
	assert.Equal(t, int64(6323048), report.LatestLedger)
	require.Len(t, report.Entries, 1)
	assert.True(t, report.Entries[0].Found)
	assert.Equal(t, int64(9425409), report.Entries[0].LiveUntilLedgerSeq)
	assert.Equal(t, key, report.Entries[0].Key)
}

func TestFetchLedgerEntryTTLs_Errors(t *testing.T) {
	key, _, _ := capturedTTLEntry(t, 0)
	keyB64 := encodedLedgerKey(t, key)
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "JSON-RPC error", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad keys"}}`, wantErr: "rpc returned error: -32602 bad keys"},
		{name: "HTML", body: `<html>down</html>`, wantErr: "unusable response"},
		{name: "not JSON", body: `{bad`, wantErr: "unusable response"},
		{name: "no latestLedger", body: `{"jsonrpc":"2.0","id":1,"result":{"entries":[]}}`, wantErr: "no latestLedger"},
		{name: "entry has no key", body: `{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"","liveUntilLedgerSeq":9}],"latestLedger":10}}`, wantErr: "an entry has no key"},
		{name: "bad key", body: `{"jsonrpc":"2.0","id":1,"result":{"entries":[{"key":"not-xdr","liveUntilLedgerSeq":9}],"latestLedger":10}}`, wantErr: "failed to decode entry key"},
		{name: "missing liveUntilLedgerSeq", body: fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":{"entries":[{"key":%q,"xdr":""}],"latestLedger":10}}`, keyB64), wantErr: "has no liveUntilLedgerSeq"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(tt.body))
			}))
			defer ts.Close()
			_, err := FetchLedgerEntryTTLs(context.Background(), ts.URL, []xdr.LedgerKey{key})
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestFetchLedgerEntryTTLs_NotFoundAndNoXDR(t *testing.T) {
	key, _, _ := capturedTTLEntry(t, 0)
	other, _, _ := capturedTTLEntry(t, 2)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An entry for another key is ignored, and a returned entry with no XDR is still found.
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"entries":[{"key":%q,"xdr":"","liveUntilLedgerSeq":77},{"key":%q,"xdr":"","liveUntilLedgerSeq":88}],"latestLedger":10}}`,
			encodedLedgerKey(t, other), encodedLedgerKey(t, key))
	}))
	defer ts.Close()
	report, err := FetchLedgerEntryTTLs(context.Background(), ts.URL, []xdr.LedgerKey{key})
	require.NoError(t, err)
	require.Len(t, report.Entries, 1)
	assert.True(t, report.Entries[0].Found)
	assert.Equal(t, int64(88), report.Entries[0].LiveUntilLedgerSeq)
	assert.Equal(t, xdr.LedgerEntryData{}, report.Entries[0].Data)
}

// ttlResponse builds a getLedgerEntries response for entries with the given key, XDR and
// live-until ledger, answered from latestLedger.
func ttlResponse(t *testing.T, latest int64, entries ...map[string]interface{}) []byte {
	t.Helper()
	for _, e := range entries {
		if k, ok := e["key"].(xdr.LedgerKey); ok {
			e["key"] = encodedLedgerKey(t, k)
		}
	}
	b, err := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "result": map[string]interface{}{
		"entries": entries, "latestLedger": latest,
	}})
	require.NoError(t, err)
	return b
}

func TestCheckExpiringContracts(t *testing.T) {
	instanceKey, instanceXDR, _ := capturedTTLEntry(t, 1) // counter v1: runs a wasm
	wasmKey, wasmXDR, _ := capturedTTLEntry(t, 2)
	assetInstanceKey, assetInstanceXDR, _ := capturedTTLEntry(t, 0) // native asset: no wasm
	instanceNoun, instanceID := ttlTargetParts(instanceKey)
	wasmNoun, wasmID := ttlTargetParts(wasmKey)
	require.Equal(t, "contract instance", instanceNoun)
	require.Equal(t, "wasm", wasmNoun)

	t.Run("warns about the instance and its derived wasm", func(t *testing.T) {
		var calls int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Params struct {
					Keys []string `json:"keys"`
				} `json:"params"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			calls++
			switch calls {
			case 1:
				assert.Equal(t, []string{encodedLedgerKey(t, instanceKey)}, req.Params.Keys)
				w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": instanceKey, "xdr": instanceXDR, "liveUntilLedgerSeq": 1500}))
			case 2:
				assert.Equal(t, []string{encodedLedgerKey(t, wasmKey)}, req.Params.Keys)
				w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": wasmKey, "xdr": wasmXDR, "liveUntilLedgerSeq": 1600}))
			default:
				t.Errorf("unexpected call %d", calls)
			}
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{instanceKey}}},
			"Test SDF Network ; September 2015", 1000, &warn)
		assert.Equal(t, 2, calls)
		out := warn.String()
		assert.Contains(t, out, fmt.Sprintf("Warning: contract instance %s expires in 500 ledgers (about 41m at about 5s per ledger); extend it with:", instanceID))
		assert.Contains(t, out, fmt.Sprintf("stellar contract extend --id %s --ledgers-to-extend 1500000 --source YOUR_SIGNING_KEY --network testnet", instanceID))
		assert.Contains(t, out, fmt.Sprintf("Warning: wasm %s expires in 600 ledgers (about 50m at about 5s per ledger); extend it with:", wasmID))
		assert.Contains(t, out, fmt.Sprintf("stellar contract extend --wasm-hash %s --ledgers-to-extend 1500000 --source YOUR_SIGNING_KEY --network testnet", wasmID))
	})

	t.Run("does not warn above the threshold", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": assetInstanceKey, "xdr": assetInstanceXDR, "liveUntilLedgerSeq": 2000}))
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{assetInstanceKey}}},
			"Test SDF Network ; September 2015", 999, &warn)
		assert.Empty(t, warn.String())
	})

	t.Run("zero disables and makes no request", func(t *testing.T) {
		var hits int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{instanceKey}}},
			"Test SDF Network ; September 2015", 0, &warn)
		assert.Zero(t, hits)
		assert.Empty(t, warn.String())
	})

	t.Run("empty footprint makes no request", func(t *testing.T) {
		var hits int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{{
			Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{},
		}}}}, "Test SDF Network ; September 2015", 1000, &warn)
		assert.Zero(t, hits)
		assert.Empty(t, warn.String())
	})

	t.Run("expired entries get restore commands", func(t *testing.T) {
		var calls int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			var req struct {
				Params struct {
					Keys []string `json:"keys"`
				} `json:"params"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			if calls == 1 {
				w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": instanceKey, "xdr": instanceXDR, "liveUntilLedgerSeq": 900}))
				return
			}
			w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": wasmKey, "xdr": wasmXDR, "liveUntilLedgerSeq": 1000}))
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadWrite: []xdr.LedgerKey{instanceKey}}},
			"Test SDF Network ; September 2015", 1000, &warn)
		assert.Equal(t, 2, calls)
		out := warn.String()
		assert.Contains(t, out, fmt.Sprintf("Warning: contract instance %s has expired (100 ledgers past its live-until ledger 900); restore and extend it with:", instanceID))
		assert.Contains(t, out, fmt.Sprintf("stellar contract restore --id %s", instanceID))
		assert.Contains(t, out, fmt.Sprintf("stellar contract extend --id %s", instanceID))
		assert.Contains(t, out, fmt.Sprintf("Warning: wasm %s has expired (0 ledgers past its live-until ledger 1000); restore and extend it with:", wasmID))
		assert.Contains(t, out, fmt.Sprintf("stellar contract restore --wasm-hash %s", wasmID))
		assert.Contains(t, out, fmt.Sprintf("stellar contract extend --wasm-hash %s", wasmID))
	})

	t.Run("lookup errors are warnings", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad keys"}}`)
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{instanceKey}}},
			"Test SDF Network ; September 2015", 1000, &warn)
		assert.Contains(t, warn.String(), "Warning: could not check contract TTLs:")
		assert.Contains(t, warn.String(), "bad keys")
	})

	t.Run("missing entry is a warning", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"entries":[],"latestLedger":1000}}`)
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{assetInstanceKey}}},
			"Test SDF Network ; September 2015", 1000, &warn)
		assert.Contains(t, warn.String(), "Warning: could not check the TTL of contract instance")
		assert.Contains(t, warn.String(), "getLedgerEntries returned no entry for it.")
	})

	t.Run("wasm lookup failure is a warning after the instance warning", func(t *testing.T) {
		var calls int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": instanceKey, "xdr": instanceXDR, "liveUntilLedgerSeq": 1500}))
				return
			}
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad wasm key"}}`)
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{instanceKey}}},
			"Test SDF Network ; September 2015", 1000, &warn)
		assert.Equal(t, 2, calls)
		assert.Contains(t, warn.String(), "Warning: contract instance")
		assert.Contains(t, warn.String(), "Warning: could not check wasm TTLs:")
	})

	t.Run("an instance without wasm does not make a second lookup", func(t *testing.T) {
		var calls int
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Write(ttlResponse(t, 1000, map[string]interface{}{"key": assetInstanceKey, "xdr": assetInstanceXDR, "liveUntilLedgerSeq": 1500}))
		}))
		defer ts.Close()
		var warn bytes.Buffer
		CheckExpiringContracts(context.Background(), ts.URL, []Footprint{{ReadOnly: []xdr.LedgerKey{assetInstanceKey}}},
			"Test SDF Network ; September 2015", 1000, &warn)
		assert.Equal(t, 1, calls)
		assert.Contains(t, warn.String(), "Warning: contract instance")
	})
}

func TestTTLHelpers(t *testing.T) {
	instanceKey, instanceXDR, _ := capturedTTLEntry(t, 1)
	wasmKey, _, _ := capturedTTLEntry(t, 2)
	accountKey := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{}}
	contractDataKey := xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractData, ContractData: &xdr.LedgerKeyContractData{
		Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol},
	}}
	// The same key twice is returned once, read-only/read-write order is preserved.
	keys := ttlKeysFromFootprints([]Footprint{
		{ReadOnly: []xdr.LedgerKey{instanceKey, accountKey, contractDataKey}, ReadWrite: []xdr.LedgerKey{wasmKey}},
		{ReadWrite: []xdr.LedgerKey{instanceKey}},
	})
	assert.Equal(t, []xdr.LedgerKey{instanceKey, wasmKey}, keys)

	var data xdr.LedgerEntryData
	require.NoError(t, xdr.SafeUnmarshalBase64(instanceXDR, &data))
	hash, ok := instanceWasmHash(data)
	require.True(t, ok)
	assert.Equal(t, wasmKey.ContractCode.Hash, hash)
	_, ok = instanceWasmHash(xdr.LedgerEntryData{})
	assert.False(t, ok)

	var ignored bytes.Buffer
	writeTTLWarnings(&ignored, TTLReport{LatestLedger: 100, Entries: []LedgerEntryTTL{
		{Key: accountKey, Found: true, LiveUntilLedgerSeq: 101},
	}}, "Test SDF Network ; September 2015", 1000)
	assert.Empty(t, ignored.String())
	assert.Equal(t, accountKey.Type.String(), ttlEntryLabel(accountKey))

	tests := []struct {
		ledgers int64
		want    string
	}{
		{0, "less than a second"},
		{1, "5s"},
		{11, "55s"},
		{12, "about 1m"},
		{720, "about 1h"},
		{24 * 720, "about 1d"},
		{2*24*720 + 3*720 + 4*12, "about 2d 3h"},
		{24*720 + 5*12, "about 1d 5m"},
		{math.MaxInt64, "a very long time"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, approximateLedgerDuration(tt.ledgers), "ledgers=%d", tt.ledgers)
	}
}

// ttlRunRPC answers simulations from the captured balance_check transactionData with its
// instructions set to actual + leeway, and answers the config and TTL lookups from captures.
func ttlRunRPC(t *testing.T, actual, latest, liveUntil int64) *httptest.Server {
	t.Helper()
	var captured SimulateTransactionResponse
	require.NoError(t, json.Unmarshal(capturedResponse(t, "balance_check"), &captured))
	var base xdr.SorobanTransactionData
	require.NoError(t, xdr.SafeUnmarshalBase64(captured.Result.TransactionData, &base))
	_, instanceXDR, _ := capturedTTLEntry(t, 0)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Keys           []string `json:"keys"`
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			if len(req.Params.Keys) == 3 {
				w.Write(capturedFile(t, "getledgerentries_config.json"))
				return
			}
			require.Len(t, req.Params.Keys, 1)
			w.Write(ttlResponse(t, latest, map[string]interface{}{"key": req.Params.Keys[0], "xdr": instanceXDR, "liveUntilLedgerSeq": liveUntil}))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.Write(capturedFile(t, "getversioninfo_testnet.json"))
		case "simulateTransaction":
			data := base
			data.Resources.Instructions = xdr.Uint32(actual + req.Params.ResourceConfig.InstructionLeeway)
			b64, err := xdr.MarshalBase64(data)
			require.NoError(t, err)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":1}}`, b64)
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
	}))
}

func TestRun_TTLWarning(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "balance_check", "fixture_id": "t", "xdr": "AAAA"}]`)

	t.Run("short TTL warns without changing stdout or exit code", func(t *testing.T) {
		ts := ttlRunRPC(t, 91406, 1000, 1050)
		defer ts.Close()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--ttl-warning-ledgers", "100"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.True(t, strings.HasPrefix(stdout.String(), "| Function | Metric |"))
		assert.NotContains(t, stdout.String(), "Warning")
		assert.NotContains(t, stdout.String(), "expires in")
		assert.Contains(t, stderr.String(), "Warning: contract instance")
		assert.Contains(t, stderr.String(), "expires in 50 ledgers")
		assert.Contains(t, stderr.String(), "stellar contract extend --id")
		assert.NotContains(t, stderr.String(), "::before")
	})

	t.Run("threshold below the remaining TTL is quiet", func(t *testing.T) {
		ts := ttlRunRPC(t, 91406, 1000, 1050)
		defer ts.Close()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--ttl-warning-ledgers", "49"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.NotContains(t, stderr.String(), "Warning: contract instance")
	})

	t.Run("zero disables", func(t *testing.T) {
		ts := ttlRunRPC(t, 91406, 1000, 1050)
		defer ts.Close()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--ttl-warning-ledgers", "0"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.NotContains(t, stderr.String(), "Warning: contract instance")
	})

	t.Run("negative exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", base, "--ttl-warning-ledgers", "-1"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "Thresholds must not be negative.")
		assert.Empty(t, stdout.String())
	})

	t.Run("lookup failure still exits 0", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Method string `json:"method"`
				Params struct {
					Keys           []string `json:"keys"`
					ResourceConfig struct {
						InstructionLeeway int64 `json:"instructionLeeway"`
					} `json:"resourceConfig"`
				} `json:"params"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			switch req.Method {
			case "getLedgerEntries":
				if len(req.Params.Keys) == 3 {
					w.Write(capturedFile(t, "getledgerentries_config.json"))
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
			case "getNetwork":
				w.Write(capturedFile(t, "getnetwork.json"))
			case "simulateTransaction":
				var captured SimulateTransactionResponse
				require.NoError(t, json.Unmarshal(capturedResponse(t, "balance_check"), &captured))
				var data xdr.SorobanTransactionData
				require.NoError(t, xdr.SafeUnmarshalBase64(captured.Result.TransactionData, &data))
				data.Resources.Instructions = xdr.Uint32(91406 + req.Params.ResourceConfig.InstructionLeeway)
				b64, err := xdr.MarshalBase64(data)
				require.NoError(t, err)
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":1}}`, b64)
			}
		}))
		defer ts.Close()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--ttl-warning-ledgers", "100"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code, stderr.String())
		assert.Contains(t, stderr.String(), "Warning: could not check contract TTLs:")
	})
}
