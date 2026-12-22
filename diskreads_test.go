package main

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
)

func classicAccountKey() xdr.LedgerKey {
	return xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount}
}

func trustlineKey() xdr.LedgerKey {
	return xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline}
}

func sorobanDataKey() xdr.LedgerKey {
	return xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractData}
}

func sorobanCodeKey() xdr.LedgerKey {
	return xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode}
}

func TestCountDiskReadEntries(t *testing.T) {
	tests := []struct {
		name     string
		ro, rw   []xdr.LedgerKey
		archived []xdr.Uint32
		want     int64
	}{
		{name: "empty footprint shows zero", want: 0},
		{name: "live Soroban entries are in memory", ro: []xdr.LedgerKey{sorobanCodeKey()}, rw: []xdr.LedgerKey{sorobanDataKey(), sorobanDataKey()}, want: 0},
		{name: "classic entries are disk reads", ro: []xdr.LedgerKey{classicAccountKey()}, rw: []xdr.LedgerKey{trustlineKey(), sorobanDataKey()}, want: 2},
		{name: "archived entries are disk reads", rw: []xdr.LedgerKey{sorobanDataKey(), sorobanDataKey(), sorobanDataKey()}, archived: []xdr.Uint32{0, 2}, want: 2},
		{name: "classic plus archived", ro: []xdr.LedgerKey{sorobanCodeKey(), classicAccountKey()}, rw: []xdr.LedgerKey{sorobanDataKey(), trustlineKey()}, archived: []xdr.Uint32{0}, want: 3},
		{name: "index out of range is ignored", rw: []xdr.LedgerKey{sorobanDataKey()}, archived: []xdr.Uint32{5}, want: 0},
		{name: "repeated index counts once", rw: []xdr.LedgerKey{sorobanDataKey()}, archived: []xdr.Uint32{0, 0}, want: 1},
		{name: "index of a classic key is not counted twice", rw: []xdr.LedgerKey{classicAccountKey()}, archived: []xdr.Uint32{0}, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := countDiskReadEntries(xdr.LedgerFootprint{ReadOnly: tt.ro, ReadWrite: tt.rw}, tt.archived)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFormatDiskReads(t *testing.T) {
	calls := []measuredCall{
		{Name: "none", DiskReadEntries: 0},
		{Name: "a|b", DiskReadEntries: 3},
	}
	want := "\nDisk-read entries (informational; classic and archived Soroban entries, simulated):\n\n" +
		"| Function | Disk-read entries | Limit | % of Limit |\n" +
		"|----------|-------------------|-------|------------|\n" +
		"| none | 0 | 100 | 0.00% |\n" +
		"| a\\|b | 3 | 100 | 3.00% |\n"
	assert.Equal(t, want, FormatDiskReads(calls, 100))
	assert.Empty(t, FormatDiskReads(nil, 100), "no calls, no section")
	assert.Empty(t, FormatDiskReads(calls, 0), "no limit, no section")
}
