package main

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// formatScVal renders a contract value on one line. Strings are quoted and bytes are hex, so the
// text of a value cannot be mistaken for another type. Text chosen by a contract can hold anything,
// so characters that do not print are written as escapes (see printable). The result still has to be
// escaped for Markdown before it goes into the report.
func formatScVal(v xdr.ScVal) string {
	switch v.Type {
	case xdr.ScValTypeScvVoid:
		return "void"
	case xdr.ScValTypeScvError:
		return formatScError(*v.Error)
	case xdr.ScValTypeScvString:
		return strconv.Quote(string(*v.Str))
	case xdr.ScValTypeScvBytes:
		return "0x" + hex.EncodeToString(*v.Bytes)
	case xdr.ScValTypeScvTimepoint:
		return time.Unix(int64(*v.Timepoint), 0).UTC().Format(time.RFC3339)
	case xdr.ScValTypeScvVec:
		var parts []string
		if vec := *v.Vec; vec != nil {
			for _, e := range *vec {
				parts = append(parts, formatScVal(e))
			}
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case xdr.ScValTypeScvMap:
		var parts []string
		if m := *v.Map; m != nil {
			for _, e := range *m {
				parts = append(parts, formatScVal(e.Key)+": "+formatScVal(e.Val))
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case xdr.ScValTypeScvLedgerKeyContractInstance:
		return "contract instance"
	}
	return printable(v.String())
}

// formatScError renders an error value the way the host does: Error(Contract, #10) for a contract's
// own code, Error(Budget, ExceededLimit) for a host error.
func formatScError(e xdr.ScError) string {
	kind := strings.TrimPrefix(e.Type.String(), "ScErrorTypeSce")
	switch {
	case e.ContractCode != nil:
		return fmt.Sprintf("Error(%s, #%d)", kind, *e.ContractCode)
	case e.Code != nil:
		return fmt.Sprintf("Error(%s, %s)", kind, strings.TrimPrefix(e.Code.String(), "ScErrorCodeScec"))
	}
	return "Error(" + kind + ")"
}

// containsScError reports whether v is an error value or holds one in a vector or map.
func containsScError(v xdr.ScVal) bool {
	switch v.Type {
	case xdr.ScValTypeScvError:
		return true
	case xdr.ScValTypeScvVec:
		if vec := *v.Vec; vec != nil {
			for _, e := range *vec {
				if containsScError(e) {
					return true
				}
			}
		}
	case xdr.ScValTypeScvMap:
		if m := *v.Map; m != nil {
			for _, e := range *m {
				if containsScError(e.Key) || containsScError(e.Val) {
					return true
				}
			}
		}
	}
	return false
}

// printable replaces every character that does not print (line breaks, terminal escapes, text
// direction marks) with its Go escape, so text from the network cannot change what a terminal or a
// CI log shows.
func printable(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		q := strconv.QuoteRune(r)
		b.WriteString(q[1 : len(q)-1])
	}
	return b.String()
}
