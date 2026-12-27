package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// ContractSize is one distinct contract named by a fixture, with the size of its wasm code
// and how that compares with the network's maximum contract size setting.
type ContractSize struct {
	Contract     string
	WasmSize     int64 // 0 when BuiltInAsset is true
	HasWasm      bool
	BuiltInAsset bool
	Limit        int64
	Pct          float64
}

// fixtureContractIDs returns the distinct contract addresses invoked by fixture calls, in the
// order they first appear. An entry that does not invoke a contract (for example a wasm upload)
// contributes nothing.
func fixtureContractIDs(fixtures []FixtureEntry) []string {
	var ids []string
	for _, f := range fixtures {
		if strings.TrimSpace(f.XDR) == "" {
			continue
		}
		var env xdr.TransactionEnvelope
		if err := xdr.SafeUnmarshalBase64(f.XDR, &env); err != nil || env.V1 == nil {
			continue
		}
		for _, op := range env.V1.Tx.Operations {
			invoke := op.Body.InvokeHostFunctionOp
			if invoke == nil {
				continue
			}
			hf := invoke.HostFunction
			if hf.Type != xdr.HostFunctionTypeHostFunctionTypeInvokeContract || hf.InvokeContract == nil {
				continue
			}
			addr := hf.InvokeContract.ContractAddress
			if addr.Type != xdr.ScAddressTypeScAddressTypeContract || addr.ContractId == nil {
				continue
			}
			s, err := addr.String()
			if err != nil {
				continue
			}
			if !slices.Contains(ids, s) {
				ids = append(ids, s)
			}
		}
	}
	return ids
}

type ledgerEntriesResponse struct {
	Result struct {
		Entries []struct {
			Key string `json:"key"`
			XDR string `json:"xdr"`
		} `json:"entries"`
		LatestLedger int64 `json:"latestLedger"`
	} `json:"result"`
	Error *rpcError `json:"error,omitempty"`
}

// decodeLedgerEntries parses a getLedgerEntries response into entries keyed by the canonical
// base64 ledger key. The key and xdr fields are the same ones FetchLedgerEntryTTLs reads.
func decodeLedgerEntries(body []byte) (map[string]xdr.LedgerEntryData, int64, error) {
	var resp ledgerEntriesResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, 0, fmt.Errorf("getLedgerEntries: failed to decode response: %w", err)
	}
	if resp.Error != nil {
		return nil, 0, fmt.Errorf("getLedgerEntries: %w", resp.Error)
	}
	if resp.Result.LatestLedger <= 0 {
		return nil, 0, errors.New("getLedgerEntries: response has no latestLedger")
	}
	entries := make(map[string]xdr.LedgerEntryData, len(resp.Result.Entries))
	for _, e := range resp.Result.Entries {
		if e.Key == "" || e.XDR == "" {
			continue
		}
		var key xdr.LedgerKey
		if err := xdr.SafeUnmarshalBase64(e.Key, &key); err != nil {
			return nil, 0, fmt.Errorf("getLedgerEntries: failed to decode entry key: %w", err)
		}
		canonical, err := xdr.MarshalBase64(key)
		if err != nil {
			return nil, 0, fmt.Errorf("encode ledger key: %w", err)
		}
		var data xdr.LedgerEntryData
		if err := xdr.SafeUnmarshalBase64(e.XDR, &data); err != nil {
			return nil, 0, fmt.Errorf("getLedgerEntries: failed to decode entry data: %w", err)
		}
		entries[canonical] = data
	}
	return entries, resp.Result.LatestLedger, nil
}

// parseContractMaxSize reads the live maximum contract size (wasm bytes) from a getLedgerEntries
// response for ConfigSettingContractMaxSizeBytes.
func parseContractMaxSize(body []byte) (int64, error) {
	entries, _, err := decodeLedgerEntries(body)
	if err != nil {
		return 0, err
	}
	for _, data := range entries {
		if data.Type != xdr.LedgerEntryTypeConfigSetting || data.ConfigSetting == nil {
			continue
		}
		cs := data.ConfigSetting
		if cs.ConfigSettingId != xdr.ConfigSettingIdConfigSettingContractMaxSizeBytes {
			continue
		}
		size, ok := cs.GetContractMaxSizeBytes()
		if !ok || int64(size) <= 0 {
			return 0, errors.New("getLedgerEntries: ContractMaxSizeBytes is missing or not above 0")
		}
		return int64(size), nil
	}
	return 0, errors.New("getLedgerEntries: no ContractMaxSizeBytes config setting in the response")
}

// contractSizeInstanceKey builds the ledger key of a contract's instance entry.
func contractSizeInstanceKey(contract string) (xdr.LedgerKey, error) {
	addr, err := contractScAddress(contract)
	if err != nil {
		return xdr.LedgerKey{}, err
	}
	return xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.LedgerKeyContractData{
			Contract:   addr,
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance},
			Durability: xdr.ContractDataDurabilityPersistent,
		},
	}, nil
}

// parseContractExecutables reads each contract's instance entry and reports what it runs: a wasm
// hash, or the built-in Stellar asset executable (which has no wasm).
func parseContractExecutables(entries map[string]xdr.LedgerEntryData, contracts []string) (map[string]xdr.ContractExecutable, error) {
	out := make(map[string]xdr.ContractExecutable, len(contracts))
	for _, contract := range contracts {
		key, err := contractSizeInstanceKey(contract)
		if err != nil {
			return nil, fmt.Errorf("contract %s: %w", contract, err)
		}
		b64, err := xdr.MarshalBase64(key)
		if err != nil {
			return nil, fmt.Errorf("encode instance key for %s: %w", contract, err)
		}
		data, ok := entries[b64]
		if !ok {
			return nil, fmt.Errorf("getLedgerEntries returned no instance entry for contract %s", contract)
		}
		if data.Type != xdr.LedgerEntryTypeContractData || data.ContractData == nil {
			return nil, fmt.Errorf("entry for contract %s is not contract data", contract)
		}
		val := data.ContractData.Val
		if val.Type != xdr.ScValTypeScvContractInstance || val.Instance == nil {
			return nil, fmt.Errorf("entry for contract %s is not a contract instance", contract)
		}
		out[contract] = val.Instance.Executable
	}
	return out, nil
}

// contractCodeKey builds the ledger key of a wasm code entry.
func contractCodeKey(hash xdr.Hash) xdr.LedgerKey {
	return xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode, ContractCode: &xdr.LedgerKeyContractCode{Hash: hash}}
}

// parseContractCodeSizes reads wasm code entries and returns their byte lengths by wasm hash.
func parseContractCodeSizes(entries map[string]xdr.LedgerEntryData, hashes []xdr.Hash) (map[xdr.Hash]int64, error) {
	out := make(map[xdr.Hash]int64, len(hashes))
	for _, hash := range hashes {
		b64, err := xdr.MarshalBase64(contractCodeKey(hash))
		if err != nil {
			return nil, fmt.Errorf("encode code key: %w", err)
		}
		data, ok := entries[b64]
		if !ok {
			return nil, fmt.Errorf("getLedgerEntries returned no code entry for wasm %x", hash[:])
		}
		if data.Type != xdr.LedgerEntryTypeContractCode || data.ContractCode == nil {
			return nil, fmt.Errorf("entry for wasm %x is not contract code", hash[:])
		}
		out[hash] = int64(len(data.ContractCode.Code))
	}
	return out, nil
}

// FetchContractSizes reads the live contract size limit and each contract's wasm size from the
// RPC. It reads the instance entries first to find each contract's wasm hash, then the code
// entries; an asset contract's StellarAsset executable has no wasm and is reported as such.
func FetchContractSizes(ctx context.Context, rpcURL string, contracts []string) ([]ContractSize, error) {
	if len(contracts) == 0 {
		return nil, nil
	}
	configKey, err := xdr.MarshalBase64(xdr.LedgerKey{
		Type:          xdr.LedgerEntryTypeConfigSetting,
		ConfigSetting: &xdr.LedgerKeyConfigSetting{ConfigSettingId: xdr.ConfigSettingIdConfigSettingContractMaxSizeBytes},
	})
	if err != nil {
		return nil, fmt.Errorf("encode contract size setting key: %w", err)
	}
	keys := []string{configKey}
	for _, contract := range contracts {
		key, err := contractSizeInstanceKey(contract)
		if err != nil {
			return nil, fmt.Errorf("contract %s: %w", contract, err)
		}
		b64, err := xdr.MarshalBase64(key)
		if err != nil {
			return nil, fmt.Errorf("encode instance key for %s: %w", contract, err)
		}
		keys = append(keys, b64)
	}
	body, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]interface{}{"keys": keys})
	if err != nil {
		return nil, err
	}
	entries, _, err := decodeLedgerEntries(body)
	if err != nil {
		return nil, err
	}
	executables, err := parseContractExecutables(entries, contracts)
	if err != nil {
		return nil, err
	}
	var hashes []xdr.Hash
	for _, contract := range contracts {
		exec := executables[contract]
		if exec.Type == xdr.ContractExecutableTypeContractExecutableWasm && exec.WasmHash != nil {
			if !slices.Contains(hashes, *exec.WasmHash) {
				hashes = append(hashes, *exec.WasmHash)
			}
		}
	}
	codeSizes := map[xdr.Hash]int64{}
	if len(hashes) > 0 {
		codeKeys := make([]string, len(hashes))
		for i, hash := range hashes {
			b64, err := xdr.MarshalBase64(contractCodeKey(hash))
			if err != nil {
				return nil, fmt.Errorf("encode code key: %w", err)
			}
			codeKeys[i] = b64
		}
		codeBody, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]interface{}{"keys": codeKeys})
		if err != nil {
			return nil, err
		}
		codeEntries, _, err := decodeLedgerEntries(codeBody)
		if err != nil {
			return nil, err
		}
		codeSizes, err = parseContractCodeSizes(codeEntries, hashes)
		if err != nil {
			return nil, err
		}
	}
	// The setting was in the first response; parse it from that response's decoded entries.
	limit := int64(0)
	for _, data := range entries {
		if data.Type == xdr.LedgerEntryTypeConfigSetting && data.ConfigSetting != nil &&
			data.ConfigSetting.ConfigSettingId == xdr.ConfigSettingIdConfigSettingContractMaxSizeBytes {
			if size, ok := data.ConfigSetting.GetContractMaxSizeBytes(); ok && int64(size) > 0 {
				limit = int64(size)
			}
		}
	}
	if limit <= 0 {
		return nil, errors.New("getLedgerEntries: no ContractMaxSizeBytes config setting in the response")
	}
	out := make([]ContractSize, 0, len(contracts))
	for _, contract := range contracts {
		cs := ContractSize{Contract: contract, Limit: limit}
		exec := executables[contract]
		switch exec.Type {
		case xdr.ContractExecutableTypeContractExecutableStellarAsset:
			cs.BuiltInAsset = true
		case xdr.ContractExecutableTypeContractExecutableWasm:
			if exec.WasmHash == nil {
				return nil, fmt.Errorf("contract %s has a wasm executable without a hash", contract)
			}
			size, ok := codeSizes[*exec.WasmHash]
			if !ok {
				return nil, fmt.Errorf("no wasm code size for contract %s (hash %x)", contract, exec.WasmHash[:])
			}
			cs.HasWasm = true
			cs.WasmSize = size
			cs.Pct = float64(size) / float64(limit) * 100
		default:
			return nil, fmt.Errorf("contract %s has an unsupported executable type %s", contract, exec.Type)
		}
		out = append(out, cs)
	}
	return out, nil
}

// FormatContractSizes renders the informational contract wasm size section.
func FormatContractSizes(sizes []ContractSize) string {
	if len(sizes) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nContract wasm size (informational; does not change the exit code unless --fail-on-wasm-size is set):\n\n")
	b.WriteString("| Contract | Wasm size | Network limit | % of limit |\n")
	b.WriteString("|----------|-----------|---------------|------------|\n")
	for _, s := range sizes {
		if s.BuiltInAsset {
			fmt.Fprintf(&b, "| %s | built-in asset (no wasm) | %s bytes | n/a |\n", escapeCell(s.Contract), formatCount(s.Limit))
			continue
		}
		fmt.Fprintf(&b, "| %s | %s bytes | %s bytes | %.2f%% |\n", escapeCell(s.Contract), formatCount(s.WasmSize), formatCount(s.Limit), s.Pct)
	}
	return b.String()
}

// contractsOverLimit returns the wasm contracts whose size exceeds the live network limit.
func contractsOverLimit(sizes []ContractSize) []ContractSize {
	var over []ContractSize
	for _, s := range sizes {
		if s.HasWasm && s.WasmSize > s.Limit {
			over = append(over, s)
		}
	}
	return over
}
