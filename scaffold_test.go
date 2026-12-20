package main

import (
	"bytes"
	"context"
	"encoding/base64"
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

func appendULEB(dst []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

func appendWasmSection(wasm []byte, id byte, content []byte) []byte {
	wasm = append(wasm, id)
	wasm = appendULEB(wasm, uint64(len(content)))
	return append(wasm, content...)
}

func wasmWithCustomSection(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	if len(name) >= 128 {
		t.Fatal("test section name too long")
	}
	wasm := []byte("\x00asm\x01\x00\x00\x00")
	// A different custom section before the spec, to check that the parser skips it.
	wasm = appendWasmSection(wasm, 0, append([]byte{1, 'x'}, []byte("junk")...))
	body := append([]byte{byte(len(name))}, []byte(name)...)
	body = append(body, content...)
	return appendWasmSection(wasm, 0, body)
}

func specFunction(name string, inputs ...xdr.ScSpecFunctionInputV0) xdr.ScSpecEntry {
	return xdr.ScSpecEntry{
		Kind: xdr.ScSpecEntryKindScSpecEntryFunctionV0,
		FunctionV0: &xdr.ScSpecFunctionV0{
			Name:   xdr.ScSymbol(name),
			Inputs: inputs,
		},
	}
}

func specInput(name string, typ xdr.ScSpecType) xdr.ScSpecFunctionInputV0 {
	return xdr.ScSpecFunctionInputV0{Name: name, Type: xdr.ScSpecTypeDef{Type: typ}}
}

func encodeSpecEntries(t *testing.T, entries ...xdr.ScSpecEntry) []byte {
	t.Helper()
	var out []byte
	for _, entry := range entries {
		text, err := xdr.MarshalBase64(entry)
		require.NoError(t, err)
		raw, err := base64.StdEncoding.DecodeString(text)
		require.NoError(t, err)
		out = append(out, raw...)
	}
	return out
}

func contractInstanceEntry(t *testing.T, contract string, exec xdr.ContractExecutable) xdr.LedgerEntryData {
	t.Helper()
	addr, err := contractScAddress(contract)
	require.NoError(t, err)
	return xdr.LedgerEntryData{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.ContractDataEntry{
			Contract:   addr,
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance},
			Durability: xdr.ContractDataDurabilityPersistent,
			Val: xdr.ScVal{
				Type:     xdr.ScValTypeScvContractInstance,
				Instance: &xdr.ScContractInstance{Executable: exec},
			},
		},
	}
}

func contractCodeEntry(hash xdr.Hash, code []byte) xdr.LedgerEntryData {
	return xdr.LedgerEntryData{
		Type:         xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.ContractCodeEntry{Hash: hash, Code: code},
	}
}

// ledgerEntriesRPC answers getLedgerEntries with the instance entry for contract data keys and
// the code entry for contract code keys.
func ledgerEntriesRPC(t *testing.T, instance xdr.LedgerEntryData, code *xdr.LedgerEntryData) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Keys []string `json:"keys"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if req.Method != "getLedgerEntries" || len(req.Params.Keys) != 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var key xdr.LedgerKey
		require.NoError(t, xdr.SafeUnmarshalBase64(req.Params.Keys[0], &key))
		var entries []string
		switch key.Type {
		case xdr.LedgerEntryTypeContractData:
			entries = []string{fmt.Sprintf(`{"xdr":%q}`, b64(t, instance))}
		case xdr.LedgerEntryTypeContractCode:
			if code != nil {
				entries = []string{fmt.Sprintf(`{"xdr":%q}`, b64(t, *code))}
			}
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"entries":[%s]}}`, strings.Join(entries, ","))
	}))
}

func TestScaffoldWritesSkeletonWithPlaceholders(t *testing.T) {
	contract := testJSONContractAddress(t)
	hash := xdr.Hash{0xab, 0xcd}
	spec := encodeSpecEntries(t,
		specFunction("__constructor", specInput("admin", xdr.ScSpecTypeScSpecTypeAddress)),
		specFunction("transfer",
			specInput("from", xdr.ScSpecTypeScSpecTypeAddress),
			specInput("to", xdr.ScSpecTypeScSpecTypeAddress),
			specInput("amount", xdr.ScSpecTypeScSpecTypeI128),
		),
		specFunction("ping"),
		specFunction("set_memo", specInput("memo", xdr.ScSpecTypeScSpecTypeSymbol), specInput("active", xdr.ScSpecTypeScSpecTypeBool)),
	)
	wasm := wasmWithCustomSection(t, "contractspecv0", spec)
	instance := contractInstanceEntry(t, contract, xdr.ContractExecutable{
		Type:     xdr.ContractExecutableTypeContractExecutableWasm,
		WasmHash: &hash,
	})
	code := contractCodeEntry(hash, wasm)
	srv := ledgerEntriesRPC(t, instance, &code)
	defer srv.Close()

	dir := t.TempDir()
	outPath := filepath.Join(dir, "fixture.json")
	var stdout, stderr bytes.Buffer
	codeExit := run(context.Background(), []string{"scaffold", "--contract", contract, "--rpc-url", srv.URL, "--output", outPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, codeExit, "stderr: %s", stderr.String())
	assert.Empty(t, stdout.String())

	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var got []struct {
		Name      string              `json:"name"`
		FixtureID string              `json:"fixture_id"`
		Contract  string              `json:"contract"`
		Function  string              `json:"function"`
		Source    string              `json:"source"`
		Args      []map[string]string `json:"args"`
	}
	require.NoError(t, json.Unmarshal(data, &got))
	require.Len(t, got, 3, "constructor must be left out")
	assert.Equal(t, "transfer", got[0].Name)
	assert.Equal(t, "scaffold_transfer", got[0].FixtureID)
	assert.Equal(t, contract, got[0].Contract)
	assert.Equal(t, "transfer", got[0].Function)
	assert.Contains(t, got[0].Source, "REPLACE:")
	require.Len(t, got[0].Args, 3)
	assert.Contains(t, got[0].Args[0]["address"], "REPLACE: from (address)")
	assert.Contains(t, got[0].Args[2]["i128"], "REPLACE: amount (i128)")
	assert.Equal(t, "ping", got[1].Function)
	assert.Empty(t, got[1].Args)
	assert.Equal(t, "set_memo", got[2].Function)
	assert.Contains(t, got[2].Args[0]["symbol"], "REPLACE: memo (symbol)")
	assert.Contains(t, got[2].Args[1]["bool"], "REPLACE: active (bool)")
	// The skeleton is valid JSON fixture input: placeholders stay obviously not real values.
	for _, entry := range got {
		for _, arg := range entry.Args {
			for _, v := range arg {
				assert.Contains(t, v, "REPLACE:", "nothing may look like a real value")
			}
		}
	}

	assert.Contains(t, stderr.String(), "1 constructor(s) skipped")
	assert.Contains(t, stderr.String(), "Next steps:")
	assert.Contains(t, stderr.String(), "budget-core --fixture")
}

func TestScaffoldPrintsToStdoutWithoutOutput(t *testing.T) {
	contract := testJSONContractAddress(t)
	hash := xdr.Hash{0x01}
	spec := encodeSpecEntries(t, specFunction("bump"))
	wasm := wasmWithCustomSection(t, "contractspecv0", spec)
	instance := contractInstanceEntry(t, contract, xdr.ContractExecutable{
		Type:     xdr.ContractExecutableTypeContractExecutableWasm,
		WasmHash: &hash,
	})
	code := contractCodeEntry(hash, wasm)
	srv := ledgerEntriesRPC(t, instance, &code)
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	codeExit := run(context.Background(), []string{"scaffold", "--contract", contract, "--rpc-url", srv.URL}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, codeExit, "stderr: %s", stderr.String())
	var got []scaffoldFixture
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got), "stdout must be JSON only: %s", stdout.String())
	require.Len(t, got, 1)
	assert.Equal(t, "bump", got[0].Function)
	assert.Contains(t, stderr.String(), "standard output")
	assert.Contains(t, stderr.String(), "Next steps:")
}

func TestScaffoldBuiltInAssetContractGivesHelpfulMessage(t *testing.T) {
	contract := testJSONContractAddress(t)
	instance := contractInstanceEntry(t, contract, xdr.ContractExecutable{
		Type: xdr.ContractExecutableTypeContractExecutableStellarAsset,
	})
	srv := ledgerEntriesRPC(t, instance, nil)
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"scaffold", "--contract", contract, "--rpc-url", srv.URL}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "Stellar Asset Contract")
	assert.Contains(t, stderr.String(), "built-in")
	assert.Contains(t, stderr.String(), "balance")
}

func TestScaffoldErrors(t *testing.T) {
	contract := testJSONContractAddress(t)

	t.Run("missing contract flag", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"scaffold"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "--contract is required")
	})
	t.Run("help", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"scaffold", "-h"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitOK, code)
		assert.Contains(t, stdout.String(), "Usage: budget-core scaffold --contract")
	})
	t.Run("contract not deployed", func(t *testing.T) {
		empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"entries":[]}}`))
		}))
		defer empty.Close()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"scaffold", "--contract", contract, "--rpc-url", empty.URL}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "no instance")
	})
	t.Run("no contract spec section", func(t *testing.T) {
		hash := xdr.Hash{0x02}
		wasm := []byte("\x00asm\x01\x00\x00\x00")
		wasm = appendWasmSection(wasm, 0, append([]byte{1, 'x'}, []byte("junk")...))
		instance := contractInstanceEntry(t, contract, xdr.ContractExecutable{
			Type:     xdr.ContractExecutableTypeContractExecutableWasm,
			WasmHash: &hash,
		})
		codeEntry := contractCodeEntry(hash, wasm)
		srv := ledgerEntriesRPC(t, instance, &codeEntry)
		defer srv.Close()
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"scaffold", "--contract", contract, "--rpc-url", srv.URL}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "contractspecv0")
	})
}

// TestScaffoldScalarLabelsAreParserKeys checks the promise in scaffoldPlaceholder: a scalar
// placeholder's key is a type the plain-JSON parser accepts, so replacing the value is enough.
func TestScaffoldScalarLabelsAreParserKeys(t *testing.T) {
	for _, typ := range []xdr.ScSpecType{
		xdr.ScSpecTypeScSpecTypeBool, xdr.ScSpecTypeScSpecTypeVoid, xdr.ScSpecTypeScSpecTypeU32, xdr.ScSpecTypeScSpecTypeI32,
		xdr.ScSpecTypeScSpecTypeU64, xdr.ScSpecTypeScSpecTypeI64, xdr.ScSpecTypeScSpecTypeU128, xdr.ScSpecTypeScSpecTypeI128,
		xdr.ScSpecTypeScSpecTypeU256, xdr.ScSpecTypeScSpecTypeI256, xdr.ScSpecTypeScSpecTypeBytes, xdr.ScSpecTypeScSpecTypeString,
		xdr.ScSpecTypeScSpecTypeSymbol, xdr.ScSpecTypeScSpecTypeAddress,
	} {
		label := specTypeLabel(xdr.ScSpecTypeDef{Type: typ})
		t.Run(label, func(t *testing.T) {
			_, err := parseTypedArg(json.RawMessage(`{"` + label + `": null}`))
			if err != nil {
				assert.NotContains(t, err.Error(), "unsupported type", "scaffold writes %q, which the parser does not know", label)
			}
		})
	}
	raw := scaffoldPlaceholder("data", xdr.ScSpecTypeDef{Type: xdr.ScSpecTypeScSpecTypeBytes})
	assert.Contains(t, string(raw), `"bytes":"REPLACE: data (bytes, hex)"`)
}

func TestScaffoldUsageErrors(t *testing.T) {
	contract := testJSONContractAddress(t)
	hash := xdr.Hash{0x01}
	spec := encodeSpecEntries(t, specFunction("f", xdr.ScSpecFunctionInputV0{Type: xdr.ScSpecTypeDef{Type: xdr.ScSpecTypeScSpecTypeU32}}))
	instance := contractInstanceEntry(t, contract, xdr.ContractExecutable{Type: xdr.ContractExecutableTypeContractExecutableWasm, WasmHash: &hash})
	code := contractCodeEntry(hash, wasmWithCustomSection(t, "contractspecv0", spec))
	srv := ledgerEntriesRPC(t, instance, &code)
	defer srv.Close()
	dir := t.TempDir()
	tests := []struct {
		name       string
		args       []string
		want       int
		wantStdout string
		wantStderr string
	}{
		{name: "unknown flag", args: []string{"scaffold", "--nope"}, want: exitError, wantStderr: "Usage: budget-core scaffold"},
		{name: "extra argument", args: []string{"scaffold", "--contract", contract, "extra"}, want: exitError, wantStderr: "takes no arguments after the options (got extra)"},
		{name: "not a contract address", args: []string{"scaffold", "--contract", "GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ"}, want: exitError, wantStderr: "Error: contract"},
		{name: "unnamed input gets a numbered name", args: []string{"scaffold", "--contract", contract, "--rpc-url", srv.URL, "--output", "-"}, want: exitOK, wantStdout: "REPLACE: arg1 (u32)"},
		{name: "output to a folder", args: []string{"scaffold", "--contract", contract, "--rpc-url", srv.URL, "--output", dir}, want: exitError, wantStderr: "Error writing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}

func TestContractFunctionsReportsEveryBrokenStep(t *testing.T) {
	contract := testJSONContractAddress(t)
	addr, err := contractScAddress(contract)
	require.NoError(t, err)
	hash := xdr.Hash{0x07}
	wasmExec := xdr.ContractExecutable{Type: xdr.ContractExecutableTypeContractExecutableWasm, WasmHash: &hash}
	goodInstance := contractInstanceEntry(t, contract, wasmExec)
	notInstance := contractInstanceEntry(t, contract, wasmExec)
	i32 := xdr.Int32(1)
	notInstance.ContractData.Val = xdr.ScVal{Type: xdr.ScValTypeScvI32, I32: &i32}
	noSpec := contractCodeEntry(hash, wasmWithCustomSection(t, "other", []byte{1}))
	notWasm := contractCodeEntry(hash, []byte("not wasm"))
	tests := []struct {
		name     string
		instance xdr.LedgerEntryData
		code     *xdr.LedgerEntryData
		want     string
	}{
		{"instance is not contract data", contractCodeEntry(hash, nil), nil, "not contract data"},
		{"contract data is not an instance", notInstance, nil, "does not hold a contract instance"},
		{"code entry missing", goodInstance, nil, "is missing on the network"},
		{"code entry of another type", goodInstance, &goodInstance, "not contract code"},
		{"code is not wasm", goodInstance, &notWasm, "read wasm custom sections"},
		{"wasm without a spec", goodInstance, &noSpec, "has no contractspecv0 custom section"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := ledgerEntriesRPC(t, tt.instance, tt.code)
			defer srv.Close()
			_, _, err := contractFunctions(context.Background(), srv.URL, addr, contract)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestFetchLedgerEntryDataErrors(t *testing.T) {
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	key := xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode, ContractCode: &xdr.LedgerKeyContractCode{Hash: xdr.Hash{1}}}
	for _, tt := range []struct{ answer, want string }{
		{`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad keys"}}`, "getLedgerEntries:"},
		{`{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"!!"}]}}`, "decode entry XDR"},
	} {
		answer = tt.answer
		_, err := fetchLedgerEntryData(context.Background(), srv.URL, []xdr.LedgerKey{key})
		require.Error(t, err, tt.answer)
		assert.Contains(t, err.Error(), tt.want)
	}
}
