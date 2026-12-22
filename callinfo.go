package main

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Limits that keep the optional sections short enough for a pull request comment.
const (
	maxValueRunes   = 200 // one return value or ledger key
	maxStateChanges = 50  // rows per call
)

// measuredCall is a measured fixture call with the simulation response it came from, for the
// sections that show more than its cost.
type measuredCall struct {
	Name string
	Cost FunctionCost
	Sim  *SimulateTransactionResponse
	// Footprint is the ledger keys the call touches, for the TTL check.
	Footprint Footprint
	// TxSize is the signed-envelope size the network checks, when TxSizeKnown; EventsSize is the
	// combined size of successful contract events and the return value (#126, #127).
	TxSize      int64
	TxSizeKnown bool
	EventsSize  int64
	// DiskReadEntries is the footprint entries counted against the disk-read entry limit.
	DiskReadEntries int64
}

// stateChange is one ledger entry a simulated call would change. Before is null for a created
// entry and After for a deleted one. The server leaves the whole list out when it is empty.
type stateChange struct {
	Type   string  `json:"type"`
	Key    string  `json:"key"`    // base64 LedgerKey XDR
	Before *string `json:"before"` // base64 LedgerEntry XDR
	After  *string `json:"after"`
}

// FormatCallResults renders what each measured call returned as a Markdown section. It only
// displays the values; nothing is checked against an expectation.
func FormatCallResults(calls []measuredCall) string {
	var b strings.Builder
	b.WriteString("\nReturn value of each measured call (simulated):\n\n")
	b.WriteString("| Function | Returned |\n")
	b.WriteString("|----------|----------|\n")
	for _, c := range calls {
		fmt.Fprintf(&b, "| %s | %s |\n", escapeCell(c.Name), returnedCell(c.Sim))
	}
	return b.String()
}

func returnedCell(sim *SimulateTransactionResponse) string {
	if len(sim.Result.Results) == 0 || sim.Result.Results[0].XDR == "" {
		return "➖ the server returned no value"
	}
	var v xdr.ScVal
	if err := xdr.SafeUnmarshalBase64(sim.Result.Results[0].XDR, &v); err != nil {
		return "➖ the value could not be decoded"
	}
	text := escapeCell(truncate(formatScVal(v), maxValueRunes))
	switch {
	case v.Type == xdr.ScValTypeScvError:
		return "⚠️ ERROR RETURNED: " + text
	case containsScError(v):
		return "⚠️ CONTAINS AN ERROR: " + text
	}
	return text
}

// FormatStateChanges renders the ledger entries each measured call creates, updates and deletes as
// a Markdown section, with the XDR size of each entry before and after.
func FormatStateChanges(calls []measuredCall) string {
	var b strings.Builder
	b.WriteString("\nLedger entries each measured call changes (simulated; sizes in bytes):\n\n")
	b.WriteString("| Function | Change | Entry | Before | After |\n")
	b.WriteString("|----------|--------|-------|--------|-------|\n")
	missing := false
	for _, c := range calls {
		name, changes := escapeCell(c.Name), c.Sim.Result.StateChanges
		if len(changes) == 0 {
			// A read-only call has no state changes to report. A call that declares written entries
			// should have some, so their absence says something about the server, not the call.
			text := "none"
			if c.Cost.WriteEntries != nil && *c.Cost.WriteEntries > 0 {
				text, missing = "not reported", true
			}
			fmt.Fprintf(&b, "| %s | %s | — | — | — |\n", name, text)
			continue
		}
		for _, ch := range changes[:min(len(changes), maxStateChanges)] {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", name, escapeCell(truncate(printable(ch.Type), 20)),
				escapeCell(truncate(formatLedgerKey(ch.Key), maxValueRunes)), entrySize(ch.Before), entrySize(ch.After))
		}
		if more := len(changes) - maxStateChanges; more > 0 {
			fmt.Fprintf(&b, "| %s | … | %d more entries not shown | — | — |\n", name, more)
		}
	}
	if missing {
		b.WriteString("\n\"not reported\": the call declares written entries, but the RPC server returned no state changes for it. The server may not support them.\n")
	}
	return b.String()
}

// entrySize returns the XDR size of a base64 LedgerEntry, "—" when there is no entry on that side
// of the change, and "?" when it is not a ledger entry.
func entrySize(entry *string) string {
	if entry == nil {
		return "—"
	}
	raw, err := base64.StdEncoding.DecodeString(*entry)
	if err != nil {
		return "?"
	}
	var e xdr.LedgerEntry
	if err := xdr.SafeUnmarshal(raw, &e); err != nil {
		return "?"
	}
	return fmt.Sprint(len(raw))
}

// formatLedgerKey names a ledger entry from its base64 LedgerKey XDR.
func formatLedgerKey(b64 string) string {
	var k xdr.LedgerKey
	if err := xdr.SafeUnmarshalBase64(b64, &k); err != nil {
		return "(the key could not be decoded)"
	}
	switch k.Type {
	case xdr.LedgerEntryTypeAccount:
		return "account " + k.Account.AccountId.Address()
	case xdr.LedgerEntryTypeContractData:
		contract, err := k.ContractData.Contract.String()
		if err != nil {
			contract = "(unknown address)"
		}
		durability := "persistent"
		if k.ContractData.Durability == xdr.ContractDataDurabilityTemporary {
			durability = "temporary"
		}
		return fmt.Sprintf("%s data %s of %s", durability, formatScVal(k.ContractData.Key), contract)
	case xdr.LedgerEntryTypeContractCode:
		return "contract code " + hex.EncodeToString(k.ContractCode.Hash[:])
	case xdr.LedgerEntryTypeTrustline:
		asset := "pool share"
		if a := k.TrustLine.Asset; a.Type != xdr.AssetTypeAssetTypePoolShare {
			asset = a.ToAsset().StringCanonical()
		} else if a.LiquidityPoolId != nil {
			if id, err := strkey.Encode(strkey.VersionByteLiquidityPool, a.LiquidityPoolId[:]); err == nil {
				asset += " " + id
			}
		}
		return printable("trustline " + asset + " of " + k.TrustLine.AccountId.Address())
	case xdr.LedgerEntryTypeTtl:
		return "ttl of " + hex.EncodeToString(k.Ttl.KeyHash[:])
	}
	return strings.TrimPrefix(k.Type.String(), "LedgerEntryType") + " " + b64
}
