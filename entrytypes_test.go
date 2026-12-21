package main

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testContractDataKey(durability xdr.ContractDataDurability, key xdr.ScVal) xdr.LedgerKey {
	contract := xdr.ContractId{1}
	return xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.LedgerKeyContractData{
			Contract:   xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract},
			Key:        key,
			Durability: durability,
		},
	}
}

func TestFootprintEntryTypes_AllTypes(t *testing.T) {
	account := xdr.MustAddress("GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	persistent := testContractDataKey(xdr.ContractDataDurabilityPersistent, scSym("Balance"))
	temporary := testContractDataKey(xdr.ContractDataDurabilityTemporary, scSym("Allowance"))
	instance := testContractDataKey(xdr.ContractDataDurabilityPersistent, xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance})
	code := xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode, ContractCode: &xdr.LedgerKeyContractCode{Hash: xdr.Hash{0xab}}}
	acct := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: account}}
	trustline := xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline, TrustLine: &xdr.LedgerKeyTrustLine{
		AccountId: account, Asset: xdr.MustNewCreditAsset("USD", account.Address()).ToTrustLineAsset()}}
	data := xdr.LedgerKey{Type: xdr.LedgerEntryTypeData, Data: &xdr.LedgerKeyData{AccountId: account, DataName: "x"}}
	ttl := xdr.LedgerKey{Type: xdr.LedgerEntryTypeTtl, Ttl: &xdr.LedgerKeyTtl{KeyHash: xdr.Hash{0xcd}}}
	unknown := xdr.LedgerKey{Type: xdr.LedgerEntryType(99)}

	f := Footprint{
		ReadOnly:  []xdr.LedgerKey{persistent, temporary, instance, code, acct, trustline, data, ttl, unknown},
		ReadWrite: []xdr.LedgerKey{persistent, temporary, instance, unknown},
	}

	counts := FootprintEntryTypes(f)
	byType := map[string]EntryTypeCount{}
	var readSum, writeSum int64
	for _, c := range counts {
		byType[c.Type] = c
		readSum += c.Read
		writeSum += c.Write
	}
	// Read counts every key; Write counts read-write keys only.
	readEntries := int64(len(f.ReadOnly) + len(f.ReadWrite))
	writeEntries := int64(len(f.ReadWrite))
	assert.Equal(t, readEntries, readSum, "type counts add up to ReadEntries")
	assert.Equal(t, writeEntries, writeSum, "type counts add up to WriteEntries")
	assert.Equal(t, EntryTypeOrder, []string{
		counts[0].Type, counts[1].Type, counts[2].Type, counts[3].Type,
		counts[4].Type, counts[5].Type, counts[6].Type,
	})

	assert.Equal(t, EntryTypeCount{Type: "persistent", Read: 2, Write: 1}, byType["persistent"])
	assert.Equal(t, EntryTypeCount{Type: "temporary", Read: 2, Write: 1}, byType["temporary"])
	assert.Equal(t, EntryTypeCount{Type: "instance", Read: 2, Write: 1}, byType["instance"])
	assert.Equal(t, EntryTypeCount{Type: "code", Read: 1, Write: 0}, byType["code"])
	assert.Equal(t, EntryTypeCount{Type: "account", Read: 1, Write: 0}, byType["account"])
	assert.Equal(t, EntryTypeCount{Type: "trustline", Read: 1, Write: 0}, byType["trustline"])
	assert.Equal(t, EntryTypeCount{Type: "other", Read: 4, Write: 1}, byType["other"])

	// With all entries: 9 read-only + 4 read-write = 13 read, 4 write.
	assert.Equal(t, int64(13), readSum)
	assert.Equal(t, int64(4), writeSum)
}

func TestFootprintEntryTypes_UnknownAndMalformedAreOther(t *testing.T) {
	keys := []xdr.LedgerKey{
		{Type: xdr.LedgerEntryType(99)},
		{Type: xdr.LedgerEntryType(2147483647)},
		{Type: xdr.LedgerEntryTypeContractData}, // nil ContractData
		{Type: xdr.LedgerEntryTypeOffer, Offer: &xdr.LedgerKeyOffer{}},
		{Type: xdr.LedgerEntryTypeConfigSetting, ConfigSetting: &xdr.LedgerKeyConfigSetting{}},
		{Type: xdr.LedgerEntryTypeContractData, ContractData: &xdr.LedgerKeyContractData{
			Key:        scSym("K"),
			Durability: xdr.ContractDataDurability(7),
		}},
	}
	assert.NotPanics(t, func() {
		f := Footprint{ReadOnly: keys, ReadWrite: keys}
		counts := FootprintEntryTypes(f)
		for _, c := range counts {
			if c.Type != "other" {
				assert.Zero(t, c.Read, "type %s should have no entries", c.Type)
				assert.Zero(t, c.Write, "type %s should have no entries", c.Type)
			}
		}
		assert.Equal(t, EntryTypeCount{Type: "other", Read: 12, Write: 6}, counts[6])
	})
}

func TestFormatEntryTypes(t *testing.T) {
	account := xdr.MustAddress("GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	persistent := testContractDataKey(xdr.ContractDataDurabilityPersistent, scSym("Balance"))
	instance := testContractDataKey(xdr.ContractDataDurabilityPersistent, xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance})
	acct := xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: account}}
	unknown := xdr.LedgerKey{Type: xdr.LedgerEntryType(99)}
	readEntries, writeEntries := int64(5), int64(1)
	calls := []measuredCall{{
		Name: "f|g",
		Cost: FunctionCost{Name: "f|g", ReadEntries: &readEntries, WriteEntries: &writeEntries},
		Footprint: Footprint{
			ReadOnly:  []xdr.LedgerKey{persistent, instance, acct, unknown},
			ReadWrite: []xdr.LedgerKey{persistent},
		},
	}}

	out := FormatEntryTypes(calls)
	assert.Contains(t, out, "Footprint entries by type")
	for _, row := range []string{
		"| f\\|g | account | 1 | 0 |",
		"| f\\|g | persistent | 2 | 1 |",
		"| f\\|g | instance | 1 | 0 |",
		"| f\\|g | other | 1 | 0 |",
		"| f\\|g | Total | 5 | 1 |",
	} {
		assert.Contains(t, out, row)
	}
	assert.NotContains(t, out, "| f\\|g | temporary |", "types with no entries are omitted")

	// The printed Total row is the cost table's ReadEntries and WriteEntries.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	total := lines[len(lines)-1]
	assert.Equal(t, "| f\\|g | Total | 5 | 1 |", total)

	// A call with no footprint still gets a zero Total row.
	empty := FormatEntryTypes([]measuredCall{{Name: "empty"}})
	assert.Contains(t, empty, "| empty | Total | 0 | 0 |")

	// Captured simulation footprints also add up to their decoded ReadEntries and WriteEntries.
	for _, file := range []string{"simulate_balance_check.json", "simulate_transfer_to_contract.json"} {
		res, err := ParseTransactionData(capturedSim(t, file).Result.TransactionData)
		require.NoError(t, err)
		var readSum, writeSum int64
		for _, ct := range FootprintEntryTypes(res.Footprint) {
			readSum += ct.Read
			writeSum += ct.Write
		}
		assert.Equal(t, res.ReadEntries, readSum, "%s ReadEntries", file)
		assert.Equal(t, res.WriteEntries, writeSum, "%s WriteEntries", file)
	}
}
