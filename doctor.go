package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

const doctorUsage = "Usage: budget-core doctor [--fixture <file>] [--rpc-url <url>]"

// doctorCheck prints one check line and tracks whether anything failed.
type doctorCheck struct {
	out    io.Writer
	failed bool
}

func (d *doctorCheck) pass(format string, args ...any) {
	fmt.Fprintf(d.out, "[PASS] "+format+"\n", args...)
}

func (d *doctorCheck) skip(format string, args ...any) {
	fmt.Fprintf(d.out, "[SKIP] "+format+"\n", args...)
}

func (d *doctorCheck) fail(advice, format string, args ...any) {
	d.failed = true
	fmt.Fprintf(d.out, "[FAIL] "+format+"\n", args...)
	if advice != "" {
		fmt.Fprintf(d.out, "       advice: %s\n", advice)
	}
}

// runDoctor checks an RPC and, with --fixture, the accounts and contracts the fixture uses.
// One failure does not stop the remaining independent checks. URLs are always redacted.
func runDoctor(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fixturePath := ""
	rpcURL := ""
	help := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help" || a == "-help":
			help = true
		case a == "--fixture" || a == "-fixture":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "--fixture needs a value.")
				fmt.Fprintln(stderr, doctorUsage)
				return exitError
			}
			i++
			fixturePath = args[i]
		case strings.HasPrefix(a, "--fixture="):
			fixturePath = a[len("--fixture="):]
		case a == "--rpc-url" || a == "-rpc-url":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "--rpc-url needs a value.")
				fmt.Fprintln(stderr, doctorUsage)
				return exitError
			}
			i++
			rpcURL = args[i]
		case strings.HasPrefix(a, "--rpc-url="):
			rpcURL = a[len("--rpc-url="):]
		default:
			fmt.Fprintf(stderr, "Unknown option %s.\n", a)
			fmt.Fprintln(stderr, doctorUsage)
			return exitError
		}
	}
	if help {
		fmt.Fprintln(stdout, doctorUsage)
		return exitOK
	}
	if rpcURL == "" {
		rpcURL = envOrDefault(rpcURLEnv, defaultRPCURL)
	}
	if u, err := url.Parse(rpcURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		fmt.Fprintln(stderr, "--rpc-url must be an absolute http(s) URL.")
		return exitError
	}

	d := &doctorCheck{out: stdout}
	host := redactURL(rpcURL)

	// 1. RPC reachable and getNetwork readable: one call answers both.
	body, networkErr := postJSONRPC(ctx, rpcURL, "getNetwork", nil)
	var protocol int
	var passphrase string
	if networkErr != nil {
		d.fail("check the RPC URL, that the server is running, and that the machine can reach it", "RPC reachable: %s did not answer getNetwork: %v", host, networkErr)
	} else {
		protocol, passphrase, networkErr = parseNetworkInfo(body)
		if networkErr != nil {
			d.fail("use a Soroban RPC endpoint whose getNetwork returns passphrase and protocolVersion", "RPC reachable: %s answered getNetwork, but %v", host, networkErr)
		} else {
			d.pass("RPC reachable: %s", host)
		}
	}

	// 2. Methods served. A JSON-RPC error other than "method not found" means the method exists
	// and rejected the placeholder parameters, which is enough for this check.
	var missing []string
	var methodErrors []string
	if protocol == 0 {
		missing = append(missing, "getNetwork")
	}
	for _, m := range []struct {
		name   string
		params any
	}{
		{"getLedgerEntries", map[string]any{"keys": []string{}}},
		{"simulateTransaction", map[string]any{"transaction": "AAAA"}},
	} {
		served, err := methodServed(ctx, rpcURL, m.name, m.params)
		if err != nil {
			methodErrors = append(methodErrors, m.name)
			continue
		}
		if !served {
			missing = append(missing, m.name)
		}
	}
	if len(missing) == 0 && len(methodErrors) == 0 {
		d.pass("Methods served: getNetwork, getLedgerEntries, simulateTransaction")
	} else {
		bad := append(append([]string(nil), missing...), methodErrors...)
		d.fail("use a Soroban RPC endpoint that serves getNetwork, getLedgerEntries and simulateTransaction", "Methods not served or unusable by %s: %s", host, strings.Join(bad, ", "))
	}

	// 3. Network and protocol.
	if networkErr == nil && protocol > 0 {
		d.pass("Network and protocol: %s, protocol %d", networkName(passphrase), protocol)
	} else {
		d.fail("check that the RPC is on the network you expect", "Network and protocol: could not be read from %s", host)
	}

	// 4. Network limits readable.
	caps, capsErr := FetchNetworkCaps(ctx, rpcURL)
	if capsErr != nil {
		d.fail("use a Soroban RPC that serves the contract compute and ledger cost config settings", "Limits readable: %v", capsErr)
	} else {
		d.pass("Limits readable: protocol %d, ledger %d; %s", caps.ProtocolVersion, caps.Ledger, formatLimits(caps.Limits))
	}

	// 5. Fixture accounts and contracts exist on the network.
	if fixturePath == "" {
		d.skip("Fixture checks: no --fixture given")
	} else {
		fixtures, err := readFixtureFile(fixturePath, stdin)
		if err != nil {
			d.fail("fix the fixture path and its JSON, then run doctor again", "Fixture readable: %v", err)
		} else {
			checkFixtureOnNetwork(ctx, rpcURL, fixtures, d)
		}
	}

	if d.failed {
		return exitError
	}
	return exitOK
}

// methodServed calls method with params and reports whether the server knows the method. A
// "method not found" error (JSON-RPC code -32601) means it does not; any other answer does.
func methodServed(ctx context.Context, rpcURL, method string, params any) (bool, error) {
	body, err := postJSONRPC(ctx, rpcURL, method, params)
	if err != nil {
		var unusable *unusableRPCError
		if errors.As(err, &unusable) {
			return false, err
		}
		return false, err
	}
	var env struct {
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return false, fmt.Errorf("response is not JSON-RPC: %w", err)
	}
	if env.Error != nil && (env.Error.Code == -32601 || strings.Contains(strings.ToLower(env.Error.Message), "method not found")) {
		return false, nil
	}
	return true, nil
}

// checkFixtureOnNetwork checks every source account and contract a fixture names with
// getLedgerEntries. Each missing entry is reported, and the rest are still checked.
func checkFixtureOnNetwork(ctx context.Context, rpcURL string, fixtures []FixtureEntry, d *doctorCheck) {
	accounts := []string{}
	contracts := []string{}
	seenAccount := map[string]bool{}
	seenContract := map[string]bool{}
	for _, f := range fixtures {
		if strings.TrimSpace(f.XDR) == "" {
			d.fail("give every fixture entry an xdr transaction envelope", "Fixture entry %s: has no xdr", f.Name)
			continue
		}
		var env xdr.TransactionEnvelope
		if err := xdr.SafeUnmarshalBase64(f.XDR, &env); err != nil || env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
			d.fail("rebuild the fixture for this network", "Fixture entry %s: cannot decode the transaction envelope", f.Name)
			continue
		}
		tx := env.V1.Tx
		account := tx.SourceAccount.ToAccountId().Address()
		if !seenAccount[account] {
			seenAccount[account] = true
			accounts = append(accounts, account)
		}
		if len(tx.Operations) != 1 || tx.Operations[0].Body.InvokeHostFunctionOp == nil {
			d.fail("each fixture entry must have one InvokeHostFunction operation", "Fixture entry %s: not an invokeContract call", f.Name)
			continue
		}
		invoke := tx.Operations[0].Body.InvokeHostFunctionOp.HostFunction
		if invoke.Type == xdr.HostFunctionTypeHostFunctionTypeInvokeContract && invoke.InvokeContract != nil {
			addr := invoke.InvokeContract.ContractAddress
			if addr.Type == xdr.ScAddressTypeScAddressTypeContract {
				c := scAddressString(addr)
				if !seenContract[c] {
					seenContract[c] = true
					contracts = append(contracts, c)
				}
			}
		}
	}

	for _, account := range accounts {
		key, err := accountLedgerKey(account)
		if err != nil {
			d.fail("fix the source account in the fixture", "Fixture source account %s: %v", account, err)
			continue
		}
		found, err := ledgerEntryExists(ctx, rpcURL, key)
		if err != nil {
			d.fail("check the RPC with the other doctor checks", "Fixture source account %s: lookup failed: %v", account, err)
		} else if !found {
			d.fail("fund or create this account on the network (on testnet, friendbot), or fix the fixture", "Fixture source account %s: not found on the network", account)
		} else {
			d.pass("Fixture source account %s exists", account)
		}
	}
	for _, contract := range contracts {
		key, err := contractInstanceKey(contract)
		if err != nil {
			d.fail("fix the contract address in the fixture", "Fixture contract %s: %v", contract, err)
			continue
		}
		found, err := ledgerEntryExists(ctx, rpcURL, key)
		if err != nil {
			d.fail("check the RPC with the other doctor checks", "Fixture contract %s: lookup failed: %v", contract, err)
		} else if !found {
			d.fail("deploy the contract on this network, or fix the fixture", "Fixture contract %s: not found on the network", contract)
		} else {
			d.pass("Fixture contract %s exists", contract)
		}
	}
}

// readFixtureFile reads and decodes a fixture JSON file.
func readFixtureFile(path string, stdin io.Reader) ([]FixtureEntry, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxInputBytes {
		return nil, fmt.Errorf("input is larger than %d bytes", maxInputBytes)
	}
	var fixtures []FixtureEntry
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&fixtures); err != nil {
		return nil, fmt.Errorf("decode fixture JSON: %w", err)
	}
	return fixtures, nil
}

// accountLedgerKey builds the ledger key of an account from its StrKey address.
func accountLedgerKey(address string) (xdr.LedgerKey, error) {
	id, err := xdr.AddressToAccountId(address)
	if err != nil {
		return xdr.LedgerKey{}, err
	}
	return xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: id}}, nil
}

// scAddressString renders an address in its StrKey form.
func scAddressString(a xdr.ScAddress) string {
	s, err := a.String()
	if err != nil {
		return "[invalid address]"
	}
	return s
}

// contractInstanceKey builds the ledger key of a contract's instance entry.
func contractInstanceKey(address string) (xdr.LedgerKey, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, address)
	if err != nil {
		return xdr.LedgerKey{}, err
	}
	var id xdr.ContractId
	copy(id[:], raw)
	contract := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id}
	return xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.LedgerKeyContractData{
			Contract:   contract,
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance},
			Durability: xdr.ContractDataDurabilityPersistent,
		},
	}, nil
}

// ledgerEntryExists asks getLedgerEntries for one key and reports whether it was returned.
func ledgerEntryExists(ctx context.Context, rpcURL string, key xdr.LedgerKey) (bool, error) {
	b64, err := xdr.MarshalBase64(key)
	if err != nil {
		return false, err
	}
	body, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]any{"keys": []string{b64}})
	if err != nil {
		return false, err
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
		return false, fmt.Errorf("failed to decode getLedgerEntries response: %w", err)
	}
	if resp.Error != nil {
		return false, resp.Error
	}
	return len(resp.Result.Entries) > 0, nil
}
