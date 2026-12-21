package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/txnbuild"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// isJSONCall reports whether the entry describes a call in plain JSON instead of XDR.
func (f FixtureEntry) isJSONCall() bool {
	return strings.TrimSpace(f.Contract) != "" || strings.TrimSpace(f.Function) != "" ||
		strings.TrimSpace(f.Source) != "" || len(strings.TrimSpace(string(f.Args))) > 0
}

// validateFixtureEntries checks the plain-JSON call form offline, before any network call:
// either xdr or contract/function/args/source, required fields present, and every argument a
// supported typed value. Errors name the entry and, for a bad argument, its 1-based position.
func validateFixtureEntries(fixtures []FixtureEntry) error {
	for _, f := range fixtures {
		hasXDR := strings.TrimSpace(f.XDR) != ""
		hasCall := f.isJSONCall()
		switch {
		case hasXDR && hasCall:
			return fmt.Errorf("fixture entry %s: give either \"xdr\" or \"contract\", \"function\", \"args\" and \"source\", not both", strconv.Quote(f.Name))
		case !hasXDR && !hasCall:
			return fmt.Errorf("fixture entry %s: give either \"xdr\" or \"contract\", \"function\", \"args\" and \"source\"", strconv.Quote(f.Name))
		case hasCall:
			if err := validateJSONCall(f); err != nil {
				return fmt.Errorf("fixture entry %s: %w", strconv.Quote(f.Name), err)
			}
		}
	}
	return nil
}

// validateJSONCall checks one plain-JSON call entry.
func validateJSONCall(f FixtureEntry) error {
	if strings.TrimSpace(f.Contract) == "" {
		return fmt.Errorf("\"contract\" is required with \"function\" and \"source\"")
	}
	if strings.TrimSpace(f.Function) == "" {
		return fmt.Errorf("\"function\" is required with \"contract\" and \"source\"")
	}
	if strings.TrimSpace(f.Source) == "" {
		return fmt.Errorf("\"source\" is required with \"contract\" and \"function\"")
	}
	if _, err := contractScAddress(f.Contract); err != nil {
		return fmt.Errorf("contract %s: %w", strconv.Quote(f.Contract), err)
	}
	if _, err := xdr.AddressToAccountId(f.Source); err != nil {
		return fmt.Errorf("source %s: not a valid Stellar account address (G...)", strconv.Quote(f.Source))
	}
	if _, err := parseFixtureArgs(f.Args); err != nil {
		return err
	}
	return nil
}

// contractScAddress decodes a C... contract address into an ScAddress.
func contractScAddress(address string) (xdr.ScAddress, error) {
	if _, err := strkey.Decode(strkey.VersionByteContract, address); err != nil {
		return xdr.ScAddress{}, fmt.Errorf("not a valid contract address (C...)")
	}
	raw, err := strkey.Decode(strkey.VersionByteContract, address)
	if err != nil {
		return xdr.ScAddress{}, err
	}
	var id xdr.ContractId
	copy(id[:], raw)
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id}, nil
}

// parseFixtureArgs decodes the "args" array of a plain-JSON call. An absent or null value is
// no arguments. Each argument must be an object with one key naming its type.
func parseFixtureArgs(raw json.RawMessage) ([]xdr.ScVal, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("\"args\" must be an array of typed values such as {\"i128\": \"1000\"}")
	}
	args := make([]xdr.ScVal, len(items))
	for i, item := range items {
		v, err := parseTypedArg(item)
		if err != nil {
			return nil, fmt.Errorf("argument %d: %w", i+1, err)
		}
		args[i] = v
	}
	return args, nil
}

// parseTypedArg decodes one argument object with exactly one type key, for example
// {"i128": "10000000"} or {"address": "G..."}. Nothing is guessed from a JSON number.
func parseTypedArg(raw json.RawMessage) (xdr.ScVal, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return xdr.ScVal{}, fmt.Errorf("each argument must be an object with one type key, such as {\"i128\": \"1000\"}")
	}
	if len(obj) != 1 {
		return xdr.ScVal{}, fmt.Errorf("each argument must have exactly one type key, such as {\"i128\": \"1000\"}")
	}
	for typ, value := range obj {
		switch typ {
		case "void":
			return xdr.ScVal{Type: xdr.ScValTypeScvVoid}, nil
		case "bool":
			var b bool
			if err := json.Unmarshal(value, &b); err != nil {
				return xdr.ScVal{}, fmt.Errorf("type \"bool\" needs true or false")
			}
			return xdr.ScVal{Type: xdr.ScValTypeScvBool, B: &b}, nil
		case "address":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			addr, err := scAddressFromStrKey(s)
			if err != nil {
				return xdr.ScVal{}, err
			}
			return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &addr}, nil
		case "symbol":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			sym := xdr.ScSymbol(s)
			return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}, nil
		case "string":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			str := xdr.ScString(s)
			return xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &str}, nil
		case "bytes":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
			b, err := hex.DecodeString(s)
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("type \"bytes\" needs hexadecimal digits")
			}
			sb := xdr.ScBytes(b)
			return xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &sb}, nil
		case "i32":
			n, err := jsonSignedInt(value, typ, 32)
			if err != nil {
				return xdr.ScVal{}, err
			}
			v := xdr.Int32(int32(n))
			return xdr.ScVal{Type: xdr.ScValTypeScvI32, I32: &v}, nil
		case "u32":
			n, err := jsonUnsignedInt(value, typ, 32)
			if err != nil {
				return xdr.ScVal{}, err
			}
			v := xdr.Uint32(uint32(n))
			return xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &v}, nil
		case "i64":
			n, err := jsonSignedInt(value, typ, 64)
			if err != nil {
				return xdr.ScVal{}, err
			}
			v := xdr.Int64(n)
			return xdr.ScVal{Type: xdr.ScValTypeScvI64, I64: &v}, nil
		case "u64":
			n, err := jsonUnsignedInt(value, typ, 64)
			if err != nil {
				return xdr.ScVal{}, err
			}
			v := xdr.Uint64(n)
			return xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: &v}, nil
		case "i128":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			parts, err := parseI128(s)
			if err != nil {
				return xdr.ScVal{}, err
			}
			return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &parts}, nil
		case "u128":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			parts, err := parseU128(s)
			if err != nil {
				return xdr.ScVal{}, err
			}
			return xdr.ScVal{Type: xdr.ScValTypeScvU128, U128: &parts}, nil
		case "i256":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			parts, err := parseI256(s)
			if err != nil {
				return xdr.ScVal{}, err
			}
			return xdr.ScVal{Type: xdr.ScValTypeScvI256, I256: &parts}, nil
		case "u256":
			s, err := jsonString(value, typ)
			if err != nil {
				return xdr.ScVal{}, err
			}
			parts, err := parseU256(s)
			if err != nil {
				return xdr.ScVal{}, err
			}
			return xdr.ScVal{Type: xdr.ScValTypeScvU256, U256: &parts}, nil
		case "vec":
			var items []json.RawMessage
			if err := json.Unmarshal(value, &items); err != nil {
				return xdr.ScVal{}, fmt.Errorf("type \"vec\" needs an array of typed values")
			}
			vals := make([]xdr.ScVal, len(items))
			for i, item := range items {
				v, err := parseTypedArg(item)
				if err != nil {
					return xdr.ScVal{}, fmt.Errorf("vec item %d: %w", i+1, err)
				}
				vals[i] = v
			}
			sv := xdr.ScVec(vals)
			p := &sv
			return xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &p}, nil
		case "map":
			var items []struct {
				Key   json.RawMessage `json:"key"`
				Value json.RawMessage `json:"value"`
			}
			if err := json.Unmarshal(value, &items); err != nil {
				return xdr.ScVal{}, fmt.Errorf("type \"map\" needs an array of {\"key\": ..., \"value\": ...} entries")
			}
			entries := make(xdr.ScMap, len(items))
			for i, item := range items {
				k, err := parseTypedArg(item.Key)
				if err != nil {
					return xdr.ScVal{}, fmt.Errorf("map entry %d key: %w", i+1, err)
				}
				v, err := parseTypedArg(item.Value)
				if err != nil {
					return xdr.ScVal{}, fmt.Errorf("map entry %d value: %w", i+1, err)
				}
				entries[i] = xdr.ScMapEntry{Key: k, Val: v}
			}
			sm := &entries
			return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &sm}, nil
		default:
			return xdr.ScVal{}, fmt.Errorf("unsupported type %s", strconv.Quote(typ))
		}
	}
	return xdr.ScVal{}, fmt.Errorf("empty argument")
}

// scAddressFromStrKey builds an ScAddress from a G... account or C... contract StrKey.
func scAddressFromStrKey(s string) (xdr.ScAddress, error) {
	version, _, err := strkey.DecodeAny(s)
	if err != nil {
		return xdr.ScAddress{}, fmt.Errorf("address %s is not a valid Stellar address", strconv.Quote(s))
	}
	switch version {
	case strkey.VersionByteAccountID:
		id, err := xdr.AddressToAccountId(s)
		if err != nil {
			return xdr.ScAddress{}, fmt.Errorf("address %s is not a valid account address", strconv.Quote(s))
		}
		return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &id}, nil
	case strkey.VersionByteContract:
		return contractScAddress(s)
	default:
		return xdr.ScAddress{}, fmt.Errorf("address %s must be a G... account or C... contract", strconv.Quote(s))
	}
}

// jsonString reads a JSON string. For 128-bit and 256-bit types the value must be a decimal
// string so large numbers do not lose precision.
func jsonString(raw json.RawMessage, typ string) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("type %q needs a string value", typ)
	}
	return s, nil
}

// jsonBigInt reads an integer from a JSON number or a decimal string.
func jsonBigInt(raw json.RawMessage, typ string) (*big.Int, error) {
	text := strings.TrimSpace(string(raw))
	s := text
	if strings.HasPrefix(text, `"`) {
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("type %q needs a decimal integer", typ)
		}
	} else if text == "" || strings.ContainsAny(text, ".eE{}[]") || text == "true" || text == "false" || text == "null" {
		return nil, fmt.Errorf("type %q needs a decimal integer", typ)
	}
	n := new(big.Int)
	if _, ok := n.SetString(s, 10); !ok {
		return nil, fmt.Errorf("type %q needs a decimal integer", typ)
	}
	return n, nil
}

// jsonSignedInt reads a signed integer and checks that it fits in bits.
func jsonSignedInt(raw json.RawMessage, typ string, bits int) (int64, error) {
	n, err := jsonBigInt(raw, typ)
	if err != nil {
		return 0, err
	}
	if !intFits(n, bits, true) {
		return 0, fmt.Errorf("type %q is out of range for a %d-bit signed integer", typ, bits)
	}
	return n.Int64(), nil
}

// jsonUnsignedInt reads an unsigned integer and checks that it fits in bits.
func jsonUnsignedInt(raw json.RawMessage, typ string, bits int) (uint64, error) {
	n, err := jsonBigInt(raw, typ)
	if err != nil {
		return 0, err
	}
	if !intFits(n, bits, false) {
		return 0, fmt.Errorf("type %q is out of range for a %d-bit unsigned integer", typ, bits)
	}
	return n.Uint64(), nil
}

// intFits reports whether n fits in bits, signed or unsigned.
func intFits(n *big.Int, bits int, signed bool) bool {
	if signed {
		limit := new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
		min := new(big.Int).Neg(new(big.Int).Set(limit))
		max := new(big.Int).Sub(limit, big.NewInt(1))
		return n.Cmp(min) >= 0 && n.Cmp(max) <= 0
	}
	if n.Sign() < 0 {
		return false
	}
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits)), big.NewInt(1))
	return n.Cmp(max) <= 0
}

func parseBigInt(s, typ string) (*big.Int, error) {
	n := new(big.Int)
	if _, ok := n.SetString(strings.TrimSpace(s), 10); !ok {
		return nil, fmt.Errorf("type %q needs a decimal integer string", typ)
	}
	return n, nil
}

// parseI128 decodes a signed 128-bit decimal string into XDR parts.
func parseI128(s string) (xdr.Int128Parts, error) {
	n, err := parseBigInt(s, "i128")
	if err != nil {
		return xdr.Int128Parts{}, err
	}
	if !intFits(n, 128, true) {
		return xdr.Int128Parts{}, fmt.Errorf("type \"i128\" is out of range for a signed 128-bit integer")
	}
	if n.Sign() < 0 {
		n.Add(n, new(big.Int).Lsh(big.NewInt(1), 128))
	}
	lo := new(big.Int).And(n, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1)))
	hi := new(big.Int).Rsh(n, 64)
	return xdr.Int128Parts{Hi: xdr.Int64(int64(hi.Uint64())), Lo: xdr.Uint64(lo.Uint64())}, nil
}

// parseU128 decodes an unsigned 128-bit decimal string into XDR parts.
func parseU128(s string) (xdr.UInt128Parts, error) {
	n, err := parseBigInt(s, "u128")
	if err != nil {
		return xdr.UInt128Parts{}, err
	}
	if !intFits(n, 128, false) {
		return xdr.UInt128Parts{}, fmt.Errorf("type \"u128\" is out of range for an unsigned 128-bit integer")
	}
	lo := new(big.Int).And(n, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1)))
	hi := new(big.Int).Rsh(n, 64)
	return xdr.UInt128Parts{Hi: xdr.Uint64(hi.Uint64()), Lo: xdr.Uint64(lo.Uint64())}, nil
}

// parseI256 decodes a signed 256-bit decimal string into XDR parts.
func parseI256(s string) (xdr.Int256Parts, error) {
	n, err := parseBigInt(s, "i256")
	if err != nil {
		return xdr.Int256Parts{}, err
	}
	if !intFits(n, 256, true) {
		return xdr.Int256Parts{}, fmt.Errorf("type \"i256\" is out of range for a signed 256-bit integer")
	}
	if n.Sign() < 0 {
		n.Add(n, new(big.Int).Lsh(big.NewInt(1), 256))
	}
	limbs := splitLimbs(n)
	return xdr.Int256Parts{HiHi: xdr.Int64(int64(limbs[0])), HiLo: xdr.Uint64(limbs[1]), LoHi: xdr.Uint64(limbs[2]), LoLo: xdr.Uint64(limbs[3])}, nil
}

// parseU256 decodes an unsigned 256-bit decimal string into XDR parts.
func parseU256(s string) (xdr.UInt256Parts, error) {
	n, err := parseBigInt(s, "u256")
	if err != nil {
		return xdr.UInt256Parts{}, err
	}
	if !intFits(n, 256, false) {
		return xdr.UInt256Parts{}, fmt.Errorf("type \"u256\" is out of range for an unsigned 256-bit integer")
	}
	limbs := splitLimbs(n)
	return xdr.UInt256Parts{HiHi: xdr.Uint64(limbs[0]), HiLo: xdr.Uint64(limbs[1]), LoHi: xdr.Uint64(limbs[2]), LoLo: xdr.Uint64(limbs[3])}, nil
}

// splitLimbs splits a non-negative integer below 2^256 into four 64-bit limbs, highest first.
func splitLimbs(n *big.Int) [4]uint64 {
	mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
	var limbs [4]uint64
	for i := 3; i >= 0; i-- {
		limbs[i] = new(big.Int).And(n, mask).Uint64()
		n = new(big.Int).Rsh(n, 64)
	}
	return limbs
}

// resolveFixtureCalls builds a transaction envelope for every plain-JSON call entry and stores it
// in the entry's XDR, so measurement and execution use the same path as XDR fixtures. Authorization
// entries the call needs are recorded by simulation and attached.
func resolveFixtureCalls(ctx context.Context, rpcURL string, fixtures []FixtureEntry) error {
	for i := range fixtures {
		f := &fixtures[i]
		if !f.isJSONCall() {
			continue
		}
		xdrText, err := buildJSONFixtureEnvelope(ctx, rpcURL, *f)
		if err != nil {
			return fmt.Errorf("fixture entry %s: %w", strconv.Quote(f.Name), err)
		}
		f.XDR = xdrText
	}
	return nil
}

// buildJSONFixtureEnvelope builds a signed-less transaction envelope for one plain-JSON call,
// records the authorization entries it needs by simulation, and returns the base64 envelope.
func buildJSONFixtureEnvelope(ctx context.Context, rpcURL string, f FixtureEntry) (string, error) {
	contract, err := contractScAddress(f.Contract)
	if err != nil {
		return "", err
	}
	args, err := parseFixtureArgs(f.Args)
	if err != nil {
		return "", err
	}
	hostFn := xdr.HostFunction{
		Type: xdr.HostFunctionTypeHostFunctionTypeInvokeContract,
		InvokeContract: &xdr.InvokeContractArgs{
			ContractAddress: contract,
			FunctionName:    xdr.ScSymbol(f.Function),
			Args:            args,
		},
	}
	draft, err := buildFixtureEnvelopeXDR(f.Source, hostFn, nil)
	if err != nil {
		return "", err
	}
	auth, err := recordFixtureAuth(ctx, rpcURL, draft)
	if err != nil {
		return "", err
	}
	if len(auth) == 0 {
		return draft, nil
	}
	return buildFixtureEnvelopeXDR(f.Source, hostFn, auth)
}

// buildFixtureEnvelopeXDR builds a base64 transaction envelope with one InvokeHostFunction
// operation. The sequence number does not matter to simulation.
func buildFixtureEnvelopeXDR(source string, hostFn xdr.HostFunction, auth []xdr.SorobanAuthorizationEntry) (string, error) {
	tx, err := txnbuild.NewTransaction(txnbuild.TransactionParams{
		SourceAccount:        &txnbuild.SimpleAccount{AccountID: source, Sequence: 1},
		IncrementSequenceNum: true,
		Operations:           []txnbuild.Operation{&txnbuild.InvokeHostFunction{HostFunction: hostFn, Auth: auth}},
		BaseFee:              txnbuild.MinBaseFee,
		Preconditions:        txnbuild.Preconditions{TimeBounds: txnbuild.NewInfiniteTimeout()},
	})
	if err != nil {
		return "", fmt.Errorf("build transaction: %w", err)
	}
	text, err := tx.Base64()
	if err != nil {
		return "", fmt.Errorf("encode transaction: %w", err)
	}
	return text, nil
}

// recordFixtureAuth simulates in "record" mode and returns the authorization entries the call
// needs, so the fixture simulates cleanly in the default enforce mode.
func recordFixtureAuth(ctx context.Context, rpcURL, envelope string) ([]xdr.SorobanAuthorizationEntry, error) {
	body, err := postJSONRPC(ctx, rpcURL, "simulateTransaction", map[string]any{"transaction": envelope, "authMode": "record"})
	if err != nil {
		return nil, err
	}
	var sim SimulateTransactionResponse
	if err := json.Unmarshal(body, &sim); err != nil {
		return nil, fmt.Errorf("decode simulateTransaction response: %w", err)
	}
	if sim.Error != nil {
		return nil, sim.Error
	}
	if sim.Result.Error != "" {
		return nil, fmt.Errorf("simulation failed while recording authorization: %s", sim.Result.Error)
	}
	var auth []xdr.SorobanAuthorizationEntry
	for _, r := range sim.Result.Results {
		for _, a := range r.Auth {
			var entry xdr.SorobanAuthorizationEntry
			if err := xdr.SafeUnmarshalBase64(a, &entry); err != nil {
				return nil, fmt.Errorf("decode authorization entry: %w", err)
			}
			auth = append(auth, entry)
		}
	}
	return auth, nil
}
