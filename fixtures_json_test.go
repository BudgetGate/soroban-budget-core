package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testAccountAddress(t *testing.T) string {
	t.Helper()
	addr, err := strkey.Encode(strkey.VersionByteAccountID, bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)
	return addr
}

func testContractAddress(t *testing.T) string {
	t.Helper()
	addr, err := strkey.Encode(strkey.VersionByteContract, bytes.Repeat([]byte{9}, 32))
	require.NoError(t, err)
	return addr
}

func TestParseTypedArg(t *testing.T) {
	account := testAccountAddress(t)
	contract := testContractAddress(t)
	tests := []struct {
		name  string
		raw   string
		check func(t *testing.T, v xdr.ScVal)
	}{
		{"i128 positive", `{"i128": "10000000"}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvI128, v.Type)
			assert.Equal(t, xdr.Int128Parts{Hi: 0, Lo: 10000000}, *v.I128)
		}},
		{"i128 negative", `{"i128": "-1"}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvI128, v.Type)
			assert.Equal(t, xdr.Int128Parts{Hi: -1, Lo: math.MaxUint64}, *v.I128)
		}},
		{"u128 max", `{"u128": "340282366920938463463374607431768211455"}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvU128, v.Type)
			assert.Equal(t, xdr.UInt128Parts{Hi: math.MaxUint64, Lo: math.MaxUint64}, *v.U128)
		}},
		{"u64 max as number", `{"u64": 18446744073709551615}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvU64, v.Type)
			assert.Equal(t, xdr.Uint64(math.MaxUint64), *v.U64)
		}},
		{"i32 negative", `{"i32": -7}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvI32, v.Type)
			assert.Equal(t, xdr.Int32(-7), *v.I32)
		}},
		{"bool", `{"bool": true}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvBool, v.Type)
			assert.True(t, *v.B)
		}},
		{"address account", fmt.Sprintf(`{"address": %q}`, account), func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvAddress, v.Type)
			assert.Equal(t, xdr.ScAddressTypeScAddressTypeAccount, v.Address.Type)
		}},
		{"address contract", fmt.Sprintf(`{"address": %q}`, contract), func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvAddress, v.Type)
			assert.Equal(t, xdr.ScAddressTypeScAddressTypeContract, v.Address.Type)
		}},
		{"symbol", `{"symbol": "transfer"}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvSymbol, v.Type)
			assert.Equal(t, xdr.ScSymbol("transfer"), *v.Sym)
		}},
		{"string", `{"string": "hello"}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvString, v.Type)
			assert.Equal(t, xdr.ScString("hello"), *v.Str)
		}},
		{"bytes", `{"bytes": "0xdeadbeef"}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvBytes, v.Type)
			assert.Equal(t, xdr.ScBytes{0xde, 0xad, 0xbe, 0xef}, *v.Bytes)
		}},
		{"void", `{"void": null}`, func(t *testing.T, v xdr.ScVal) {
			assert.Equal(t, xdr.ScValTypeScvVoid, v.Type)
		}},
		{"vec", `{"vec": [{"u32": 1}, {"symbol": "a"}]}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvVec, v.Type)
			require.NotNil(t, v.Vec)
			require.Len(t, **v.Vec, 2)
			assert.Equal(t, xdr.ScValTypeScvU32, (**v.Vec)[0].Type)
			assert.Equal(t, xdr.ScValTypeScvSymbol, (**v.Vec)[1].Type)
		}},
		{"map", `{"map": [{"key": {"symbol": "k"}, "value": {"i128": "5"}}]}`, func(t *testing.T, v xdr.ScVal) {
			require.Equal(t, xdr.ScValTypeScvMap, v.Type)
			require.NotNil(t, v.Map)
			require.Len(t, **v.Map, 1)
			assert.Equal(t, xdr.ScValTypeScvSymbol, (**v.Map)[0].Key.Type)
			assert.Equal(t, xdr.ScValTypeScvI128, (**v.Map)[0].Val.Type)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := parseTypedArg(json.RawMessage(tt.raw))
			require.NoError(t, err)
			tt.check(t, v)
		})
	}

	bad := []struct {
		name string
		raw  string
		want string
	}{
		{"unsupported type", `{"f64": "1.5"}`, `unsupported type "f64"`},
		{"two keys", `{"i128": "1", "u32": 2}`, "exactly one type key"},
		{"i128 as number", `{"i128": 10000000}`, "needs a string value"},
		{"i32 fraction", `{"i32": 1.5}`, "decimal integer"},
		{"u32 negative", `{"u32": -1}`, "out of range"},
		{"u64 too large", `{"u64": "18446744073709551616"}`, "out of range"},
		{"i128 too large", `{"i128": "170141183460469231731687303715884105728"}`, "out of range"},
		{"bad bytes", `{"bytes": "zz"}`, "hexadecimal"},
		{"bad address", `{"address": "not-an-address"}`, "not a valid Stellar address"},
	}
	for _, tt := range bad {
		t.Run("error "+tt.name, func(t *testing.T) {
			_, err := parseTypedArg(json.RawMessage(tt.raw))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestValidateFixtureEntries(t *testing.T) {
	account := testAccountAddress(t)
	contract := testContractAddress(t)

	t.Run("valid XDR entry unchanged", func(t *testing.T) {
		assert.NoError(t, validateFixtureEntries([]FixtureEntry{{Name: "f", XDR: "AAAA"}}))
	})
	t.Run("valid JSON call", func(t *testing.T) {
		assert.NoError(t, validateFixtureEntries([]FixtureEntry{{Name: "transfer", Contract: contract, Function: "transfer", Source: account, Args: json.RawMessage(`[{"i128": "1"}]`)}}))
	})
	t.Run("both xdr and call fields", func(t *testing.T) {
		err := validateFixtureEntries([]FixtureEntry{{Name: "both", XDR: "AAAA", Contract: contract, Function: "transfer", Source: account}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `fixture entry "both"`)
		assert.Contains(t, err.Error(), "not both")
	})
	t.Run("neither xdr nor call fields", func(t *testing.T) {
		err := validateFixtureEntries([]FixtureEntry{{Name: "empty"}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `fixture entry "empty"`)
	})
	t.Run("missing source", func(t *testing.T) {
		err := validateFixtureEntries([]FixtureEntry{{Name: "call", Contract: contract, Function: "transfer"}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "source")
	})
	t.Run("unsupported type names entry and argument", func(t *testing.T) {
		err := validateFixtureEntries([]FixtureEntry{{Name: "mint", Contract: contract, Function: "mint", Source: account, Args: json.RawMessage(fmt.Sprintf(`[{"address": %q}, {"f64": "1.5"}]`, account))}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `fixture entry "mint"`)
		assert.Contains(t, err.Error(), "argument 2")
		assert.Contains(t, err.Error(), `unsupported type "f64"`)
	})
	t.Run("bad contract", func(t *testing.T) {
		err := validateFixtureEntries([]FixtureEntry{{Name: "badc", Contract: "notacontract", Function: "f", Source: account}})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `fixture entry "badc"`)
		assert.Contains(t, err.Error(), "contract")
	})
}

func TestJSONFixtureRunBuildsEnvelopeAndRecordsAuth(t *testing.T) {
	account := testAccountAddress(t)
	contract := testContractAddress(t)
	contractAddr, err := contractScAddress(contract)
	require.NoError(t, err)
	authEntry := xdr.SorobanAuthorizationEntry{
		Credentials: xdr.SorobanCredentials{Type: xdr.SorobanCredentialsTypeSorobanCredentialsSourceAccount},
		RootInvocation: xdr.SorobanAuthorizedInvocation{
			Function: xdr.SorobanAuthorizedFunction{
				Type:       xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn,
				ContractFn: &xdr.InvokeContractArgs{ContractAddress: contractAddr, FunctionName: "transfer"},
			},
		},
	}
	authB64 := b64(t, authEntry)

	var draftTx, finalTx string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Transaction    string `json:"transaction"`
				AuthMode       string `json:"authMode"`
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		case "simulateTransaction":
			if req.Params.AuthMode == "record" {
				draftTx = req.Params.Transaction
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"results":[{"auth":[%q]}],"latestLedger":1}}`, authB64)
				return
			}
			finalTx = req.Params.Transaction
			pad := max(req.Params.ResourceConfig.InstructionLeeway, 50000)
			txData := xdr.SorobanTransactionData{
				Resources: xdr.SorobanResources{
					Instructions:  xdr.Uint32(91406 + pad),
					DiskReadBytes: 144,
					WriteBytes:    52,
				},
			}
			data, err := xdr.MarshalBase64(txData)
			require.NoError(t, err)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":1}}`, data)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	fixturePath := filepath.Join(dir, "fixture.json")
	fixture := fmt.Sprintf(`[{"name":"transfer","fixture_id":"json_1","contract":%q,"function":"transfer","source":%q,"args":[{"address":%q},{"i128":"10000000"},{"symbol":"memo"}]}]`, contract, account, account)
	require.NoError(t, os.WriteFile(fixturePath, []byte(fixture), 0o644))
	outPath := filepath.Join(dir, "snapshot.json")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--fixture", fixturePath, "--rpc-url", srv.URL, "--output-json", outPath, "--ttl-warning-ledgers", "0"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	require.NotEmpty(t, draftTx, "record simulation must be called")
	require.NotEmpty(t, finalTx, "measure simulation must be called")

	decodeOp := func(t *testing.T, tx string) (xdr.InvokeContractArgs, []xdr.SorobanAuthorizationEntry) {
		t.Helper()
		var env xdr.TransactionEnvelope
		require.NoError(t, xdr.SafeUnmarshalBase64(tx, &env))
		require.NotNil(t, env.V1)
		require.Len(t, env.V1.Tx.Operations, 1)
		body := env.V1.Tx.Operations[0].Body
		require.Equal(t, xdr.OperationTypeInvokeHostFunction, body.Type)
		require.NotNil(t, body.InvokeHostFunctionOp)
		hostFn := body.InvokeHostFunctionOp.HostFunction
		require.Equal(t, xdr.HostFunctionTypeHostFunctionTypeInvokeContract, hostFn.Type)
		require.NotNil(t, hostFn.InvokeContract)
		return *hostFn.InvokeContract, body.InvokeHostFunctionOp.Auth
	}

	draftInvoke, draftAuth := decodeOp(t, draftTx)
	assert.Empty(t, draftAuth, "draft has no authorization before recording")
	assert.Equal(t, xdr.ScSymbol("transfer"), draftInvoke.FunctionName)
	require.Len(t, draftInvoke.Args, 3)
	assert.Equal(t, xdr.ScValTypeScvAddress, draftInvoke.Args[0].Type)
	assert.Equal(t, xdr.ScValTypeScvI128, draftInvoke.Args[1].Type)
	assert.Equal(t, xdr.Uint64(10000000), draftInvoke.Args[1].I128.Lo)
	assert.Equal(t, xdr.ScValTypeScvSymbol, draftInvoke.Args[2].Type)

	finalInvoke, finalAuth := decodeOp(t, finalTx)
	assert.Equal(t, draftInvoke.FunctionName, finalInvoke.FunctionName)
	require.Len(t, finalAuth, 1, "recorded authorization entry must be attached to the measured envelope")
	assert.Equal(t, xdr.ScValTypeScvAddress, finalInvoke.Args[0].Type)

	snapData, err := os.ReadFile(outPath)
	require.NoError(t, err)
	assert.Contains(t, string(snapData), `"name": "transfer"`)
	assert.Contains(t, string(snapData), `"cpu_instructions": 91406`)
}

func TestJSONFixtureRecordFailureExits2(t *testing.T) {
	account := testAccountAddress(t)
	contract := testContractAddress(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		case "simulateTransaction":
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"error":"HostError: missing argument"}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	fixturePath := filepath.Join(t.TempDir(), "fixture.json")
	fixture := fmt.Sprintf(`[{"name":"mint","contract":%q,"function":"mint","source":%q,"args":[{"u32":1}]}]`, contract, account)
	require.NoError(t, os.WriteFile(fixturePath, []byte(fixture), 0o644))

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--fixture", fixturePath, "--rpc-url", srv.URL, "--ttl-warning-ledgers", "0"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), `fixture entry "mint"`)
	assert.Contains(t, stderr.String(), "HostError: missing argument")
}
