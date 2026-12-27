package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

type contractSizeMeta struct {
	WasmContract  string `json:"wasm_contract"`
	AssetContract string `json:"asset_contract"`
	Limit         int64  `json:"limit"`
	WasmSize      int64  `json:"wasm_size"`
}

func TestContractSizeParserUsesCapturedEntries(t *testing.T) {
	body, err := os.ReadFile("testdata/getledgerentries_contract_size.json")
	if err != nil {
		t.Fatal(err)
	}
	metaBytes, err := os.ReadFile("testdata/contract_size_meta.json")
	if err != nil {
		t.Fatal(err)
	}
	var meta contractSizeMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	limit, err := parseContractMaxSize(body)
	if err != nil || limit != meta.Limit {
		t.Fatalf("parseContractMaxSize = %d, %v; want %d", limit, err, meta.Limit)
	}
	entries, ledger, err := decodeLedgerEntries(body)
	if err != nil || ledger == 0 {
		t.Fatalf("decodeLedgerEntries = ledger %d, %v", ledger, err)
	}
	contracts := []string{meta.WasmContract, meta.AssetContract}
	execs, err := parseContractExecutables(entries, contracts)
	if err != nil {
		t.Fatal(err)
	}
	wasmExec := execs[meta.WasmContract]
	if wasmExec.Type != xdr.ContractExecutableTypeContractExecutableWasm || wasmExec.WasmHash == nil {
		t.Fatalf("wasm contract executable = %+v", wasmExec)
	}
	if ex := execs[meta.AssetContract]; ex.Type != xdr.ContractExecutableTypeContractExecutableStellarAsset {
		t.Fatalf("asset contract executable = %+v, want StellarAsset", ex)
	}
	sizes, err := parseContractCodeSizes(entries, []xdr.Hash{*wasmExec.WasmHash})
	if err != nil || sizes[*wasmExec.WasmHash] != meta.WasmSize {
		t.Fatalf("parseContractCodeSizes = %d, %v; want %d", sizes[*wasmExec.WasmHash], err, meta.WasmSize)
	}

	rendered := FormatContractSizes([]ContractSize{
		{Contract: meta.WasmContract, WasmSize: meta.WasmSize, HasWasm: true, Limit: meta.Limit, Pct: float64(meta.WasmSize) / float64(meta.Limit) * 100},
		{Contract: meta.AssetContract, BuiltInAsset: true, Limit: meta.Limit},
	})
	for _, want := range []string{
		"Contract wasm size", meta.WasmContract, "12,345 bytes", "262,144 bytes", "4.71%",
		meta.AssetContract, "built-in asset (no wasm)", "n/a",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("format missing %q:\n%s", want, rendered)
		}
	}
	over := contractsOverLimit([]ContractSize{{Contract: "C", WasmSize: 300000, HasWasm: true, Limit: 262144}})
	if len(over) != 1 {
		t.Fatalf("contractsOverLimit = %v, want one", over)
	}
	if len(contractsOverLimit([]ContractSize{{Contract: "C", BuiltInAsset: true, Limit: 1}})) != 0 {
		t.Fatal("built-in asset counted as over limit")
	}
}

func TestFixtureContractIDsFindsDistinctInvokedContracts(t *testing.T) {
	metaBytes, err := os.ReadFile("testdata/contract_size_meta.json")
	if err != nil {
		t.Fatal(err)
	}
	var meta contractSizeMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	addr1, err := contractScAddress(meta.WasmContract)
	if err != nil {
		t.Fatal(err)
	}
	addr2, err := contractScAddress(meta.AssetContract)
	if err != nil {
		t.Fatal(err)
	}
	source := "GAWVWYFBIVDITVMZWH3FTFWCHZS35STVXBYIUUDPN4SXZ5WTIVZRO3G6"
	makeFixture := func(addr xdr.ScAddress) FixtureEntry {
		hf := xdr.HostFunction{Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract, InvokeContract: &xdr.InvokeContractArgs{ContractAddress: addr, FunctionName: "bump"}}
		x, err := buildFixtureEnvelopeXDR(source, hf, nil)
		if err != nil {
			t.Fatal(err)
		}
		return FixtureEntry{Name: "bump", FixtureID: "f", XDR: x}
	}
	ids := fixtureContractIDs([]FixtureEntry{makeFixture(addr1), makeFixture(addr2), makeFixture(addr1)})
	if len(ids) != 2 || ids[0] != meta.WasmContract || ids[1] != meta.AssetContract {
		t.Fatalf("fixtureContractIDs = %v, want [%s %s]", ids, meta.WasmContract, meta.AssetContract)
	}
}
