package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

const scaffoldUsage = `Usage: budget-core scaffold --contract <C...> [--rpc-url <url>] [--output <file>]

Write a fixture skeleton (JSON fixture calls, see SCHEMA.md) with one entry per public function in
the contract's spec, with argument names and types as clear placeholders. Fill the placeholders in,
then measure with: budget-core --fixture <file>.

Options:
  --contract <C...>   Contract address to read the interface of (required).
  --rpc-url <url>     Soroban RPC URL (default: $SOROBAN_RPC_URL if set, else ` + defaultRPCURL + `).
  --output <file>     Write the skeleton to this file instead of standard output.
`

// scaffoldFixture is one entry of the fixture skeleton. It uses the plain-JSON call form from
// SCHEMA.md so the user only needs to replace the placeholders.
type scaffoldFixture struct {
	Name      string            `json:"name"`
	FixtureID string            `json:"fixture_id"`
	Contract  string            `json:"contract"`
	Function  string            `json:"function"`
	Source    string            `json:"source"`
	Args      []json.RawMessage `json:"args"`
}

const scaffoldSourcePlaceholder = "REPLACE: funded account address (G...)"

// runScaffold implements "budget-core scaffold".
func runScaffold(ctx context.Context, args []string, _ io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scaffold", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	contract := fs.String("contract", "", "Contract address (C...) to read the interface of.")
	rpcURL := fs.String("rpc-url", "", "Soroban RPC URL (default: $SOROBAN_RPC_URL if set, else "+defaultRPCURL+").")
	output := fs.String("output", "", "Write the skeleton to this file instead of standard output.")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, scaffoldUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "Error: %v\n", err)
		fmt.Fprint(stderr, scaffoldUsage)
		return exitError
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "Error: scaffold takes no arguments after the options (got %s).\n", strings.Join(fs.Args(), " "))
		fmt.Fprint(stderr, scaffoldUsage)
		return exitError
	}
	if strings.TrimSpace(*contract) == "" {
		fmt.Fprintln(stderr, "Error: --contract is required, for example: budget-core scaffold --contract C...")
		fmt.Fprint(stderr, scaffoldUsage)
		return exitError
	}
	if *rpcURL == "" {
		*rpcURL = envOrDefault(rpcURLEnv, defaultRPCURL)
	}
	address, err := contractScAddress(*contract)
	if err != nil {
		fmt.Fprintf(stderr, "Error: contract %s: %v\n", strconv.Quote(*contract), err)
		return exitError
	}

	functions, skippedConstructors, err := contractFunctions(ctx, *rpcURL, address, *contract)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitError
	}

	skeleton := make([]scaffoldFixture, 0, len(functions))
	for _, fn := range functions {
		entry := scaffoldFixture{
			Name:      string(fn.Name),
			FixtureID: "scaffold_" + string(fn.Name),
			Contract:  *contract,
			Function:  string(fn.Name),
			Source:    scaffoldSourcePlaceholder,
			Args:      make([]json.RawMessage, 0, len(fn.Inputs)),
		}
		for i, input := range fn.Inputs {
			argName := string(input.Name)
			if argName == "" {
				argName = "arg" + strconv.Itoa(i+1)
			}
			entry.Args = append(entry.Args, scaffoldPlaceholder(argName, input.Type))
		}
		skeleton = append(skeleton, entry)
	}
	data, err := json.MarshalIndent(skeleton, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "Error encoding fixture skeleton: %v\n", err)
		return exitError
	}
	data = append(data, '\n')

	dest := "standard output"
	if *output != "" && *output != "-" {
		if err := writeFileAtomic(*output, func(w io.Writer) error {
			_, err := w.Write(data)
			return err
		}); err != nil {
			fmt.Fprintf(stderr, "Error writing %s: %v\n", *output, err)
			return exitError
		}
		dest = *output
	} else {
		if _, err := stdout.Write(data); err != nil {
			fmt.Fprintf(stderr, "Error writing skeleton: %v\n", err)
			return exitError
		}
	}

	fmt.Fprintf(stderr, "Wrote fixture skeleton for contract %s to %s: %d function(s)", *contract, dest, len(skeleton))
	if skippedConstructors > 0 {
		fmt.Fprintf(stderr, ", %d constructor(s) skipped (constructors cannot be called directly)", skippedConstructors)
	}
	fmt.Fprintln(stderr, ".")
	if len(skeleton) == 0 {
		fmt.Fprintln(stderr, "The contract spec has no public functions to scaffold.")
	}
	fmt.Fprintf(stderr, `Next steps:
  1. Replace every "REPLACE: ..." placeholder in "args" with a real typed value (for example {"i128": "10000000"}).
  2. Set "source" to a funded account address (G...) on the network.
  3. Measure: budget-core --fixture <file> --rpc-url <url> --output-json snapshot.json
`)
	return exitOK
}

// scaffoldPlaceholder returns one typed argument object whose value clearly says what to replace.
func scaffoldPlaceholder(argName string, typ xdr.ScSpecTypeDef) json.RawMessage {
	label := specTypeLabel(typ)
	// Scalar types use the same type key as the plain-JSON call parser, so once the placeholder is
	// replaced the value is valid. Vec, map, option, result, tuple, bytesN and user-defined types
	// keep their spec type name as the key so the user sees what to write.
	value := "REPLACE: " + argName + " (" + label + ")"
	if typ.Type == xdr.ScSpecTypeScSpecTypeBytes {
		value = "REPLACE: " + argName + " (" + label + ", hex)"
	}
	b, _ := json.Marshal(map[string]string{label: value})
	return b
}

// specTypeLabel returns the Soroban spec name of a type, such as "address" or "i128".
func specTypeLabel(typ xdr.ScSpecTypeDef) string {
	const prefix = "ScSpecTypeScSpecType"
	name := typ.Type.String()
	if strings.HasPrefix(name, prefix) {
		name = strings.TrimPrefix(name, prefix)
	}
	return strings.ToLower(name)
}

// contractFunctions reads the contract instance and wasm from the RPC, parses the contractspecv0
// custom section, and returns the public functions in spec order. Constructors are counted and
// left out, because they cannot be called directly (they run only when the contract is deployed).
func contractFunctions(ctx context.Context, rpcURL string, contract xdr.ScAddress, contractText string) ([]xdr.ScSpecFunctionV0, int, error) {
	instanceKey := xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.LedgerKeyContractData{
			Contract:   contract,
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance},
			Durability: xdr.ContractDataDurabilityPersistent,
		},
	}
	entries, err := fetchLedgerEntryData(ctx, rpcURL, []xdr.LedgerKey{instanceKey})
	if err != nil {
		return nil, 0, err
	}
	if len(entries) == 0 {
		return nil, 0, fmt.Errorf("contract %s has no instance on the network (is it deployed on this network?)", contractText)
	}
	contractData, ok := entries[0].GetContractData()
	if !ok {
		return nil, 0, fmt.Errorf("contract %s: instance entry is %s, not contract data", contractText, entries[0].Type)
	}
	instance, ok := contractData.Val.GetInstance()
	if !ok {
		return nil, 0, fmt.Errorf("contract %s: contract data entry does not hold a contract instance", contractText)
	}
	switch instance.Executable.Type {
	case xdr.ContractExecutableTypeContractExecutableStellarAsset:
		return nil, 0, fmt.Errorf("contract %s is a built-in Stellar Asset Contract (an asset, not custom wasm). Its interface is fixed (balance, allowance, transfer, ...), so there is no contract spec to scaffold. Write calls to balance or transfer by hand as JSON fixture entries instead", contractText)
	case xdr.ContractExecutableTypeContractExecutableWasm:
		if instance.Executable.WasmHash == nil {
			return nil, 0, fmt.Errorf("contract %s: wasm executable has no code hash", contractText)
		}
	default:
		return nil, 0, fmt.Errorf("contract %s has an executable type this tool cannot read (%s)", contractText, instance.Executable.Type)
	}

	codeKey := xdr.LedgerKey{
		Type:         xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.LedgerKeyContractCode{Hash: *instance.Executable.WasmHash},
	}
	codeEntries, err := fetchLedgerEntryData(ctx, rpcURL, []xdr.LedgerKey{codeKey})
	if err != nil {
		return nil, 0, err
	}
	if len(codeEntries) == 0 {
		return nil, 0, fmt.Errorf("contract %s: wasm code entry %x is missing on the network", contractText, instance.Executable.WasmHash)
	}
	codeEntry, ok := codeEntries[0].GetContractCode()
	if !ok {
		return nil, 0, fmt.Errorf("contract %s: code entry is %s, not contract code", contractText, codeEntries[0].Type)
	}
	section, found, err := wasmCustomSection(codeEntry.Code, "contractspecv0")
	if err != nil {
		return nil, 0, fmt.Errorf("contract %s: read wasm custom sections: %w", contractText, err)
	}
	if !found {
		return nil, 0, fmt.Errorf("contract %s has no contractspecv0 custom section in its wasm, so it declares no interface to scaffold from", contractText)
	}
	spec, err := parseContractSpec(section)
	if err != nil {
		return nil, 0, fmt.Errorf("contract %s: %w", contractText, err)
	}
	var functions []xdr.ScSpecFunctionV0
	constructors := 0
	for _, entry := range spec {
		if entry.Kind != xdr.ScSpecEntryKindScSpecEntryFunctionV0 || entry.FunctionV0 == nil {
			continue
		}
		fn := *entry.FunctionV0
		if isConstructorName(string(fn.Name)) {
			constructors++
			continue
		}
		functions = append(functions, fn)
	}
	return functions, constructors, nil
}

// isConstructorName reports whether a spec function is the Soroban constructor, which runs only
// during deployment and cannot be invoked directly.
func isConstructorName(name string) bool {
	return name == "__constructor"
}

// fetchLedgerEntryData calls getLedgerEntries and decodes each returned entry.
func fetchLedgerEntryData(ctx context.Context, rpcURL string, keys []xdr.LedgerKey) ([]xdr.LedgerEntryData, error) {
	encoded := make([]string, len(keys))
	for i, key := range keys {
		b64, err := xdr.MarshalBase64(key)
		if err != nil {
			return nil, fmt.Errorf("encode ledger key: %w", err)
		}
		encoded[i] = b64
	}
	body, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]any{"keys": encoded})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result struct {
			Entries []struct {
				XDR string `json:"xdr"`
			} `json:"entries"`
		} `json:"result"`
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("getLedgerEntries: decode response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("getLedgerEntries: %w", resp.Error)
	}
	out := make([]xdr.LedgerEntryData, 0, len(resp.Result.Entries))
	for _, entry := range resp.Result.Entries {
		var data xdr.LedgerEntryData
		if err := xdr.SafeUnmarshalBase64(entry.XDR, &data); err != nil {
			return nil, fmt.Errorf("getLedgerEntries: decode entry XDR: %w", err)
		}
		out = append(out, data)
	}
	return out, nil
}

// wasmCustomSection returns the contents of the named custom section of a wasm module.
func wasmCustomSection(wasm []byte, name string) ([]byte, bool, error) {
	if len(wasm) < 8 || string(wasm[:4]) != "\x00asm" {
		return nil, false, fmt.Errorf("not a wasm module (bad magic)")
	}
	rest := wasm[8:]
	for len(rest) > 0 {
		id := rest[0]
		rest = rest[1:]
		size, n, err := readULEB128(rest)
		if err != nil {
			return nil, false, fmt.Errorf("section size: %w", err)
		}
		rest = rest[n:]
		if uint64(len(rest)) < size {
			return nil, false, fmt.Errorf("section extends past end of wasm")
		}
		content := rest[:size]
		rest = rest[size:]
		if id != 0 {
			continue
		}
		nameLen, n, err := readULEB128(content)
		if err != nil {
			return nil, false, fmt.Errorf("custom section name length: %w", err)
		}
		content = content[n:]
		if uint64(len(content)) < nameLen {
			return nil, false, fmt.Errorf("custom section name extends past section end")
		}
		sectionName := string(content[:nameLen])
		content = content[nameLen:]
		if sectionName == name {
			return content, true, nil
		}
	}
	return nil, false, nil
}

// readULEB128 reads an unsigned LEB128 integer, returning the value and bytes consumed.
func readULEB128(b []byte) (uint64, int, error) {
	var value uint64
	for i := 0; i < len(b) && i < 10; i++ {
		value |= uint64(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			return value, i + 1, nil
		}
	}
	return 0, 0, fmt.Errorf("invalid or truncated ULEB128 value")
}

// parseContractSpec decodes the concatenated XDR ScSpecEntry values of a contractspecv0 section.
func parseContractSpec(section []byte) ([]xdr.ScSpecEntry, error) {
	dec := xdr.NewBytesDecoder()
	var entries []xdr.ScSpecEntry
	rest := section
	for len(rest) > 0 {
		var entry xdr.ScSpecEntry
		n, err := dec.DecodeBytes(&entry, rest)
		if err != nil {
			return nil, fmt.Errorf("decode contract spec: %w", err)
		}
		if n <= 0 {
			return nil, fmt.Errorf("decode contract spec: no input consumed")
		}
		entries = append(entries, entry)
		rest = rest[n:]
	}
	return entries, nil
}
