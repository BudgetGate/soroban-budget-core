package main

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// EntryTypeOrder is the display order of footprint entry types: the storage types first, then
// the other ledger key types and the catch-all.
var EntryTypeOrder = []string{
	"persistent",
	"temporary",
	"instance",
	"code",
	"account",
	"trustline",
	"other",
}

// EntryTypeCount is the number of footprint keys of one type. Read counts every key (read-only
// and read-write), like ReadEntries; Write counts read-write keys only, like WriteEntries.
type EntryTypeCount struct {
	Type  string
	Read  int64
	Write int64
}

// entryTypeFor returns the display type of one ledger key. A key of an unknown type (or a
// contract data key with an unknown durability) is "other"; it never panics on a malformed key.
func entryTypeFor(k xdr.LedgerKey) string {
	switch k.Type {
	case xdr.LedgerEntryTypeAccount:
		return "account"
	case xdr.LedgerEntryTypeTrustline:
		return "trustline"
	case xdr.LedgerEntryTypeContractCode:
		return "code"
	case xdr.LedgerEntryTypeContractData:
		if k.ContractData == nil {
			return "other"
		}
		if k.ContractData.Key.Type == xdr.ScValTypeScvLedgerKeyContractInstance {
			return "instance"
		}
		switch k.ContractData.Durability {
		case xdr.ContractDataDurabilityTemporary:
			return "temporary"
		case xdr.ContractDataDurabilityPersistent:
			return "persistent"
		default:
			return "other"
		}
	default:
		return "other"
	}
}

// FootprintEntryTypes counts a footprint's entries by type, in EntryTypeOrder. The Read column
// adds up to ReadEntries (every footprint key) and the Write column to WriteEntries (read-write
// keys), so the breakdown can never disagree with the cost table.
func FootprintEntryTypes(f Footprint) []EntryTypeCount {
	counts := make([]EntryTypeCount, len(EntryTypeOrder))
	index := make(map[string]int, len(EntryTypeOrder))
	for i, name := range EntryTypeOrder {
		counts[i] = EntryTypeCount{Type: name}
		index[name] = i
	}
	for _, k := range f.ReadOnly {
		counts[index[entryTypeFor(k)]].Read++
	}
	for _, k := range f.ReadWrite {
		c := &counts[index[entryTypeFor(k)]]
		c.Read++
		c.Write++
	}
	return counts
}

// FormatEntryTypes renders each measured call's footprint entries by storage and ledger key type
// as a Markdown section. It only displays the footprint; the snapshot format is unchanged.
func FormatEntryTypes(calls []measuredCall) string {
	var b strings.Builder
	b.WriteString("\nFootprint entries by type (simulated; Read includes read-write entries, Write counts read-write entries):\n\n")
	b.WriteString("| Function | Type | Read | Write |\n")
	b.WriteString("|----------|------|------|-------|\n")
	for _, c := range calls {
		name := escapeCell(c.Name)
		counts := FootprintEntryTypes(c.Footprint)
		var readTotal, writeTotal int64
		for _, ct := range counts {
			readTotal += ct.Read
			writeTotal += ct.Write
			if ct.Read == 0 && ct.Write == 0 {
				continue
			}
			fmt.Fprintf(&b, "| %s | %s | %d | %d |\n", name, ct.Type, ct.Read, ct.Write)
		}
		fmt.Fprintf(&b, "| %s | Total | %d | %d |\n", name, readTotal, writeTotal)
	}
	return b.String()
}
