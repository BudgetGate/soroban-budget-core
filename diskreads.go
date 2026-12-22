package main

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// countDiskReadEntries counts the footprint entries that count against the network's disk-read
// entry limit (TxMaxDiskReadEntries). Since protocol 23, CAP-0066 ("Soroban In-memory Read
// Resource", https://github.com/stellar/stellar-protocol/blob/master/core/cap-0066.md) splits
// reads in two: live Soroban entries (contract data and code) are read from memory and do not
// count, while classic entries (account, trustline, offer, ...) and archived Soroban entries are
// disk reads. Classic keys are recognised by their type, and archived Soroban entries by the
// indices in the transaction's archivedSorobanEntries, which refer to the read-write footprint.
// An index that is out of range, repeated, or points at a classic key is ignored, so no entry is
// counted twice.
func countDiskReadEntries(f xdr.LedgerFootprint, archived []xdr.Uint32) int64 {
	var n int64
	for _, k := range f.ReadOnly {
		if isClassicKey(k) {
			n++
		}
	}
	for _, k := range f.ReadWrite {
		if isClassicKey(k) {
			n++
		}
	}
	seen := make(map[xdr.Uint32]bool, len(archived))
	for _, idx := range archived {
		if seen[idx] || int(idx) >= len(f.ReadWrite) || isClassicKey(f.ReadWrite[idx]) {
			continue
		}
		seen[idx] = true
		n++
	}
	return n
}

// isClassicKey reports whether a ledger key is a classic (non-Soroban) entry.
func isClassicKey(k xdr.LedgerKey) bool {
	switch k.Type {
	case xdr.LedgerEntryTypeContractData, xdr.LedgerEntryTypeContractCode:
		return false
	default:
		return true
	}
}

// FormatDiskReads renders each measured call's disk-read entries and their share of the network
// limit as an informational Markdown section. It does not change the snapshot or any threshold.
// It prints nothing without calls or a limit.
func FormatDiskReads(calls []measuredCall, limit int64) string {
	if len(calls) == 0 || limit <= 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nDisk-read entries (informational; classic and archived Soroban entries, simulated):\n\n")
	b.WriteString("| Function | Disk-read entries | Limit | % of Limit |\n")
	b.WriteString("|----------|-------------------|-------|------------|\n")
	for _, c := range calls {
		fmt.Fprintf(&b, "| %s | %d | %d | %.2f%% |\n", escapeCell(c.Name), c.DiskReadEntries, limit, float64(c.DiskReadEntries)/float64(limit)*100)
	}
	return b.String()
}
