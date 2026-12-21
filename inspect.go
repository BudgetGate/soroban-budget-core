package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

const inspectUsage = "Usage: budget-core inspect <fixture.json>"

// runInspect decodes a fixture into readable calls. It needs no network and never signs.
func runInspect(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var files []string
	for _, a := range args {
		switch a {
		case "-h", "--help", "-help":
			fmt.Fprintln(stdout, inspectUsage)
			return exitOK
		default:
			if strings.HasPrefix(a, "-") && a != "-" {
				fmt.Fprintf(stderr, "Unknown option %s.\n", a)
				fmt.Fprintln(stderr, inspectUsage)
				return exitError
			}
			files = append(files, a)
		}
	}
	if len(files) != 1 {
		fmt.Fprintln(stderr, inspectUsage)
		return exitError
	}
	path := files[0]
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error opening fixture: %v\n", err)
		return exitError
	}
	if len(data) > maxInputBytes {
		fmt.Fprintf(stderr, "Error reading fixture: input is larger than %d bytes\n", maxInputBytes)
		return exitError
	}
	var fixtures []FixtureEntry
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&fixtures); err != nil {
		fmt.Fprintf(stderr, "Error decoding fixture JSON: %v\n", err)
		return exitError
	}
	code := exitOK
	for i, f := range fixtures {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "Entry %d: %s\n", i+1, f.Name)
		lines, err := describeFixtureEntry(f)
		if err != nil {
			fmt.Fprintf(stdout, "  error: %v\n", err)
			code = exitError
			continue
		}
		for _, line := range lines {
			fmt.Fprintln(stdout, "  "+line)
		}
	}
	return code
}

// describeFixtureEntry decodes one entry's transaction envelope into display lines.
func describeFixtureEntry(f FixtureEntry) ([]string, error) {
	if strings.TrimSpace(f.XDR) == "" {
		return nil, fmt.Errorf("entry has no xdr")
	}
	var env xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(f.XDR, &env); err != nil {
		return nil, fmt.Errorf("failed to decode the transaction: %w", err)
	}
	if env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
		return nil, fmt.Errorf("not a v1 transaction envelope")
	}
	tx := env.V1.Tx
	source := tx.SourceAccount.ToAccountId().Address()
	if len(tx.Operations) != 1 || tx.Operations[0].Body.InvokeHostFunctionOp == nil {
		return []string{"source: " + source, "error: transaction must have exactly one InvokeHostFunction operation"}, fmt.Errorf("not an InvokeHostFunction call")
	}
	op := tx.Operations[0]
	if op.SourceAccount != nil {
		source = op.SourceAccount.ToAccountId().Address()
	}
	invoke := op.Body.InvokeHostFunctionOp
	fn := invoke.HostFunction
	var contract, function string
	var args []xdr.ScVal
	switch fn.Type {
	case xdr.HostFunctionTypeHostFunctionTypeInvokeContract:
		if fn.InvokeContract == nil {
			return nil, fmt.Errorf("invokeContract host function is empty")
		}
		contract = scAddressText(fn.InvokeContract.ContractAddress)
		function = string(fn.InvokeContract.FunctionName)
		args = fn.InvokeContract.Args
	default:
		kind := strings.TrimPrefix(fn.Type.String(), "HostFunctionTypeHostFunctionType")
		return []string{
			"source: " + source,
			"contract: —",
			"function: " + kind,
			"args: []",
			fmt.Sprintf("auth entries: %d", len(invoke.Auth)),
		}, nil
	}
	rendered := make([]string, len(args))
	for i, a := range args {
		rendered[i] = readableScVal(a)
	}
	return []string{
		"source: " + source,
		"contract: " + contract,
		"function: " + printable(function),
		"args: [" + strings.Join(rendered, ", ") + "]",
		fmt.Sprintf("auth entries: %d", len(invoke.Auth)),
	}, nil
}

// scAddressText renders a contract or account address as its StrKey form.
func scAddressText(a xdr.ScAddress) string {
	s, err := a.String()
	if err != nil {
		return "[invalid address]"
	}
	return s
}

// readableScVal renders common contract values for inspect: addresses, integers, symbols,
// strings, bytes, booleans and nested vectors and maps. Unknown types fall back to formatScVal.
func readableScVal(v xdr.ScVal) string {
	switch v.Type {
	case xdr.ScValTypeScvBool:
		return strconv.FormatBool(bool(*v.B))
	case xdr.ScValTypeScvVoid:
		return "void"
	case xdr.ScValTypeScvAddress:
		if v.Address == nil {
			return "address"
		}
		return scAddressText(*v.Address)
	case xdr.ScValTypeScvI32:
		return strconv.FormatInt(int64(*v.I32), 10)
	case xdr.ScValTypeScvI64:
		return strconv.FormatInt(int64(*v.I64), 10)
	case xdr.ScValTypeScvU32:
		return strconv.FormatUint(uint64(*v.U32), 10)
	case xdr.ScValTypeScvU64:
		return strconv.FormatUint(uint64(*v.U64), 10)
	case xdr.ScValTypeScvI128:
		return i128SignedText(int64(v.I128.Hi), uint64(v.I128.Lo))
	case xdr.ScValTypeScvU128:
		return i128UnsignedText(uint64(v.U128.Hi), uint64(v.U128.Lo))
	case xdr.ScValTypeScvI256:
		return i256Text(v.I256)
	case xdr.ScValTypeScvU256:
		return i256UnsignedText(v.U256)
	case xdr.ScValTypeScvSymbol:
		return printable(string(*v.Sym))
	case xdr.ScValTypeScvString:
		return strconv.Quote(string(*v.Str))
	case xdr.ScValTypeScvBytes:
		return "0x" + hex.EncodeToString(*v.Bytes)
	case xdr.ScValTypeScvVec:
		var parts []string
		if vec := *v.Vec; vec != nil {
			for _, e := range *vec {
				parts = append(parts, readableScVal(e))
			}
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case xdr.ScValTypeScvMap:
		var parts []string
		if m := *v.Map; m != nil {
			for _, e := range *m {
				parts = append(parts, readableScVal(e.Key)+": "+readableScVal(e.Val))
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case xdr.ScValTypeScvTimepoint:
		return strconv.FormatUint(uint64(*v.Timepoint), 10)
	case xdr.ScValTypeScvDuration:
		return strconv.FormatUint(uint64(*v.Duration), 10)
	}
	return formatScVal(v)
}

// i128SignedText renders a signed 128-bit integer from its signed high half and unsigned low half.
func i128SignedText(hi int64, lo uint64) string {
	n := new(big.Int).SetInt64(hi)
	n.Lsh(n, 64)
	n.Add(n, new(big.Int).SetUint64(lo))
	return n.String()
}

// i128UnsignedText renders an unsigned 128-bit integer from its two 64-bit halves.
func i128UnsignedText(hi, lo uint64) string {
	n := new(big.Int).SetUint64(hi)
	n.Lsh(n, 64)
	n.Or(n, new(big.Int).SetUint64(lo))
	return n.String()
}

// i256UnsignedText renders an unsigned 256-bit integer from its four 64-bit limbs.
func i256UnsignedText(parts *xdr.UInt256Parts) string {
	n := new(big.Int)
	if parts == nil {
		return "0"
	}
	for _, limb := range []uint64{uint64(parts.HiHi), uint64(parts.HiLo), uint64(parts.LoHi), uint64(parts.LoLo)} {
		n.Lsh(n, 64)
		n.Or(n, new(big.Int).SetUint64(limb))
	}
	return n.String()
}

// i256Text renders a signed 256-bit integer from its signed top limb and three unsigned limbs.
func i256Text(parts *xdr.Int256Parts) string {
	if parts == nil {
		return "0"
	}
	n := new(big.Int).SetInt64(int64(parts.HiHi))
	for _, limb := range []uint64{uint64(parts.HiLo), uint64(parts.LoHi), uint64(parts.LoLo)} {
		n.Lsh(n, 64)
		n.Add(n, new(big.Int).SetUint64(limb))
	}
	return n.String()
}
