package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// maxFootprintKeyRunes bounds a rendered contract-data key in the report. A longer key keeps its
// start and a digest of the full text, so two keys that share a prefix stay distinguishable.
const maxFootprintKeyRunes = 80

// FunctionFootprint is one measured call and the ledger entries its simulation declared.
type FunctionFootprint struct {
	Name      string
	Footprint Footprint
}

// FormatFootprints renders the footprint section printed with --show-footprint, one row per
// ledger entry in fixture order. Function names and entry descriptions are escaped for Markdown.
func FormatFootprints(functions []FunctionFootprint) string {
	var b strings.Builder
	b.WriteString("\nFootprint of each measured call (from the simulation's transactionData):\n\n")
	b.WriteString("| Function | Access | Entry |\n")
	b.WriteString("|----------|--------|-------|\n")
	for _, fn := range functions {
		wrote := false
		for _, key := range fn.Footprint.ReadOnly {
			fmt.Fprintf(&b, "| %s | read-only | %s |\n", escapeCell(fn.Name), escapeCell(describeLedgerKey(key)))
			wrote = true
		}
		for _, key := range fn.Footprint.ReadWrite {
			fmt.Fprintf(&b, "| %s | read-write | %s |\n", escapeCell(fn.Name), escapeCell(describeLedgerKey(key)))
			wrote = true
		}
		if !wrote {
			fmt.Fprintf(&b, "| %s | — | none |\n", escapeCell(fn.Name))
		}
	}
	return b.String()
}

// describeLedgerKey renders a footprint entry in readable form: what kind of entry it is and the
// values that identify it.
func describeLedgerKey(key xdr.LedgerKey) string {
	switch key.Type {
	case xdr.LedgerEntryTypeAccount:
		if a := key.Account; a != nil {
			return "account " + a.AccountId.Address()
		}
	case xdr.LedgerEntryTypeTrustline:
		if tl := key.TrustLine; tl != nil {
			return "trustline " + tl.AccountId.Address() + " asset " + formatTrustLineAsset(tl.Asset)
		}
	case xdr.LedgerEntryTypeContractData:
		if cd := key.ContractData; cd != nil {
			contract := formatScAddress(cd.Contract)
			if cd.Key.Type == xdr.ScValTypeScvLedgerKeyContractInstance {
				return "contract instance " + contract
			}
			return fmt.Sprintf("contract data (%s) on %s key %s", formatDurability(cd.Durability), contract, shortenFootprintKey(formatKeyScVal(cd.Key, 0)))
		}
	case xdr.LedgerEntryTypeContractCode:
		if cc := key.ContractCode; cc != nil {
			return "contract code " + hex.EncodeToString(cc.Hash[:])
		}
	case xdr.LedgerEntryTypeData:
		if d := key.Data; d != nil {
			return fmt.Sprintf("account data %s name %q", d.AccountId.Address(), string(d.DataName))
		}
	case xdr.LedgerEntryTypeOffer:
		if o := key.Offer; o != nil {
			return fmt.Sprintf("offer %d of %s", int64(o.OfferId), o.SellerId.Address())
		}
	case xdr.LedgerEntryTypeClaimableBalance:
		if cb := key.ClaimableBalance; cb != nil {
			return fmt.Sprintf("claimable balance %v", cb.BalanceId)
		}
	case xdr.LedgerEntryTypeLiquidityPool:
		if lp := key.LiquidityPool; lp != nil {
			return "liquidity pool " + hex.EncodeToString(lp.LiquidityPoolId[:])
		}
	case xdr.LedgerEntryTypeConfigSetting:
		if cs := key.ConfigSetting; cs != nil {
			return "config setting " + strings.TrimPrefix(strings.TrimPrefix(cs.ConfigSettingId.String(), "ConfigSettingId"), "ConfigSetting")
		}
	case xdr.LedgerEntryTypeTtl:
		if ttl := key.Ttl; ttl != nil {
			return "ttl of " + hex.EncodeToString(ttl.KeyHash[:])
		}
	}
	return "ledger entry (" + key.Type.String() + ")"
}

// formatScAddress renders a contract or account address from a footprint key.
func formatScAddress(a xdr.ScAddress) string {
	valid := false
	switch a.Type {
	case xdr.ScAddressTypeScAddressTypeAccount:
		valid = a.AccountId != nil
	case xdr.ScAddressTypeScAddressTypeContract:
		valid = a.ContractId != nil
	case xdr.ScAddressTypeScAddressTypeMuxedAccount:
		valid = a.MuxedAccount != nil
	case xdr.ScAddressTypeScAddressTypeClaimableBalance:
		valid = a.ClaimableBalanceId != nil
	case xdr.ScAddressTypeScAddressTypeLiquidityPool:
		valid = a.LiquidityPoolId != nil
	case xdr.ScAddressTypeScAddressTypeMuxedContract:
		valid = a.MuxedContract != nil
	}
	if valid {
		if s, err := a.String(); err == nil {
			return s
		}
	}
	return a.Type.String()
}

// formatDurability names a contract-data durability in lower case for the report.
func formatDurability(d xdr.ContractDataDurability) string {
	switch d {
	case xdr.ContractDataDurabilityTemporary:
		return "temporary"
	case xdr.ContractDataDurabilityPersistent:
		return "persistent"
	}
	return d.String()
}

// formatTrustLineAsset renders a trustline asset as code and issuer, or its pool id.
func formatTrustLineAsset(a xdr.TrustLineAsset) string {
	if a.Type == xdr.AssetTypeAssetTypePoolShare {
		if a.LiquidityPoolId != nil {
			return "liquidity pool share " + hex.EncodeToString(a.LiquidityPoolId[:])
		}
		return "liquidity pool share"
	}
	return a.ToAsset().String()
}

// formatKeyScVal renders a contract-data key. depth bounds nested vectors and maps; an over-long
// rendering is shortened with a digest by shortenFootprintKey.
func formatKeyScVal(v xdr.ScVal, depth int) string {
	if depth > 4 {
		return "…"
	}
	switch v.Type {
	case xdr.ScValTypeScvBool:
		if v.B != nil {
			return strconv.FormatBool(*v.B)
		}
	case xdr.ScValTypeScvVoid:
		return "void"
	case xdr.ScValTypeScvU32:
		if v.U32 != nil {
			return strconv.FormatUint(uint64(*v.U32), 10)
		}
	case xdr.ScValTypeScvI32:
		if v.I32 != nil {
			return strconv.FormatInt(int64(*v.I32), 10)
		}
	case xdr.ScValTypeScvU64:
		if v.U64 != nil {
			return strconv.FormatUint(uint64(*v.U64), 10)
		}
	case xdr.ScValTypeScvI64:
		if v.I64 != nil {
			return strconv.FormatInt(int64(*v.I64), 10)
		}
	case xdr.ScValTypeScvTimepoint:
		if v.Timepoint != nil {
			return strconv.FormatUint(uint64(*v.Timepoint), 10)
		}
	case xdr.ScValTypeScvDuration:
		if v.Duration != nil {
			return strconv.FormatUint(uint64(*v.Duration), 10)
		}
	case xdr.ScValTypeScvBytes:
		if v.Bytes != nil {
			return "bytes(" + hex.EncodeToString(*v.Bytes) + ")"
		}
	case xdr.ScValTypeScvString:
		if v.Str != nil {
			return strconv.Quote(string(*v.Str))
		}
	case xdr.ScValTypeScvSymbol:
		if v.Sym != nil {
			return "symbol(" + strconv.Quote(string(*v.Sym)) + ")"
		}
	case xdr.ScValTypeScvVec:
		if v.Vec != nil && *v.Vec != nil {
			parts := make([]string, len(**v.Vec))
			for i, item := range **v.Vec {
				parts[i] = formatKeyScVal(item, depth+1)
			}
			return "[" + strings.Join(parts, ", ") + "]"
		}
	case xdr.ScValTypeScvMap:
		if v.Map != nil && *v.Map != nil {
			parts := make([]string, len(**v.Map))
			for i, item := range **v.Map {
				parts[i] = formatKeyScVal(item.Key, depth+1) + ": " + formatKeyScVal(item.Val, depth+1)
			}
			return "{" + strings.Join(parts, ", ") + "}"
		}
	case xdr.ScValTypeScvAddress:
		if v.Address != nil {
			return formatScAddress(*v.Address)
		}
	case xdr.ScValTypeScvLedgerKeyContractInstance:
		return "contract instance"
	}
	return v.Type.String()
}

// shortenFootprintKey keeps a long rendered key readable and unambiguous: its first runes plus a
// digest of the full text. Short keys are returned unchanged.
func shortenFootprintKey(s string) string {
	r := []rune(s)
	if len(r) <= maxFootprintKeyRunes {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	digest := hex.EncodeToString(sum[:6])
	const ellipsisAndMark = "… #"
	keep := maxFootprintKeyRunes - len([]rune(ellipsisAndMark)) - len(digest)
	return string(r[:keep]) + ellipsisAndMark + digest
}
