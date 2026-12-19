package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// defaultTTLWarningLedgers is about seven days at Stellar's usual five-second ledger close time.
// It is testnet's minimum persistent-entry TTL, so a contract with less than one minimum period
// left is within the window in which the weekly Counter check can catch it.
const defaultTTLWarningLedgers int64 = 120_960

// extendLedgers is the extension suggested in the warning: 1,500,000 ledgers, about 86 days,
// the value testdata/counter/README.md uses for these contracts.
const extendLedgers int64 = 1_500_000

// ledgerCloseSeconds is the approximate time between ledgers, used for the TTL estimate only.
const ledgerCloseSeconds = 5

// LedgerEntryTTL is one requested entry's live-until ledger from getLedgerEntries. Found is false
// when the RPC returned no entry for the key. Data is decoded when available, for finding a
// contract instance's wasm hash.
type LedgerEntryTTL struct {
	Key                xdr.LedgerKey
	LiveUntilLedgerSeq int64
	Found              bool
	Data               xdr.LedgerEntryData
}

// TTLReport is a getLedgerEntries answer for a set of keys: the latest ledger at the answer and
// one entry per requested key, in request order.
type TTLReport struct {
	LatestLedger int64
	Entries      []LedgerEntryTTL
}

// FetchLedgerEntryTTLs asks getLedgerEntries for the live-until ledger of each key. The response's
// "key", "liveUntilLedgerSeq" and "latestLedger" fields were confirmed from a real testnet
// getLedgerEntries response (testdata/getledgerentries_ttl.json).
func FetchLedgerEntryTTLs(ctx context.Context, rpcURL string, keys []xdr.LedgerKey) (TTLReport, error) {
	encoded := make([]string, len(keys))
	index := make(map[string]int, len(keys))
	for i, key := range keys {
		b64, err := xdr.MarshalBase64(key)
		if err != nil {
			return TTLReport{}, fmt.Errorf("encode ledger key: %w", err)
		}
		encoded[i] = b64
		index[b64] = i
	}
	body, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]interface{}{"keys": encoded})
	if err != nil {
		return TTLReport{}, err
	}
	var resp struct {
		Result struct {
			Entries []struct {
				Key                string `json:"key"`
				XDR                string `json:"xdr"`
				LiveUntilLedgerSeq *int64 `json:"liveUntilLedgerSeq"`
			} `json:"entries"`
			LatestLedger int64 `json:"latestLedger"`
		} `json:"result"`
		Error *rpcError `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return TTLReport{}, fmt.Errorf("getLedgerEntries: failed to decode response: %w", err)
	}
	if resp.Error != nil {
		return TTLReport{}, fmt.Errorf("getLedgerEntries: %w", resp.Error)
	}
	if resp.Result.LatestLedger <= 0 {
		return TTLReport{}, fmt.Errorf("getLedgerEntries: response has no latestLedger")
	}
	entries := make([]LedgerEntryTTL, len(keys))
	for i, key := range keys {
		entries[i].Key = key
	}
	for _, e := range resp.Result.Entries {
		var responseKey xdr.LedgerKey
		if e.Key == "" {
			return TTLReport{}, fmt.Errorf("getLedgerEntries: an entry has no key")
		}
		if err := xdr.SafeUnmarshalBase64(e.Key, &responseKey); err != nil {
			return TTLReport{}, fmt.Errorf("getLedgerEntries: failed to decode entry key: %w", err)
		}
		b64, err := xdr.MarshalBase64(responseKey)
		if err != nil {
			return TTLReport{}, fmt.Errorf("encode ledger key: %w", err)
		}
		i, ok := index[b64]
		if !ok {
			continue // an entry for a key core did not ask for; ignore it
		}
		if e.LiveUntilLedgerSeq == nil {
			return TTLReport{}, fmt.Errorf("getLedgerEntries: entry for %s has no liveUntilLedgerSeq", ttlEntryLabel(keys[i]))
		}
		entries[i].Found = true
		entries[i].LiveUntilLedgerSeq = *e.LiveUntilLedgerSeq
		if e.XDR != "" {
			_ = xdr.SafeUnmarshalBase64(e.XDR, &entries[i].Data)
		}
	}
	return TTLReport{LatestLedger: resp.Result.LatestLedger, Entries: entries}, nil
}

// CheckExpiringContracts warns on warn when a contract instance or wasm in the measured
// footprints expires within warningLedgers of the lookup's latest ledger. It never returns an
// error: the measurement succeeded, so a failed lookup or a short TTL is only a warning.
func CheckExpiringContracts(ctx context.Context, rpcURL string, footprints []Footprint, passphrase string, warningLedgers int64, warn io.Writer) {
	if warningLedgers <= 0 {
		return
	}
	keys := ttlKeysFromFootprints(footprints)
	if len(keys) == 0 {
		return
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if b64, err := xdr.MarshalBase64(key); err == nil {
			seen[b64] = true
		}
	}

	report, err := FetchLedgerEntryTTLs(ctx, rpcURL, keys)
	if err != nil {
		fmt.Fprintf(warn, "Warning: could not check contract TTLs: %v\n", err)
	} else {
		writeTTLWarnings(warn, report, passphrase, warningLedgers)
	}

	// The instance entry names the wasm its contract runs, so its code TTL can be checked too
	// even though the simulation's footprint usually does not list the code entry itself.
	var extra []xdr.LedgerKey
	if err == nil {
		for _, entry := range report.Entries {
			if !entry.Found || !isContractInstanceKey(entry.Key) {
				continue
			}
			hash, ok := instanceWasmHash(entry.Data)
			if !ok {
				continue
			}
			codeKey := xdr.LedgerKey{
				Type:         xdr.LedgerEntryTypeContractCode,
				ContractCode: &xdr.LedgerKeyContractCode{Hash: hash},
			}
			b64, err := xdr.MarshalBase64(codeKey)
			if err != nil || seen[b64] {
				continue
			}
			seen[b64] = true
			extra = append(extra, codeKey)
		}
	}
	if len(extra) == 0 {
		return
	}
	wasmReport, err := FetchLedgerEntryTTLs(ctx, rpcURL, extra)
	if err != nil {
		fmt.Fprintf(warn, "Warning: could not check wasm TTLs: %v\n", err)
		return
	}
	writeTTLWarnings(warn, wasmReport, passphrase, warningLedgers)
}

// ttlKeysFromFootprints returns the contract-instance and contract-code keys touched by the
// measured calls, in footprint order and without duplicates.
func ttlKeysFromFootprints(footprints []Footprint) []xdr.LedgerKey {
	seen := map[string]bool{}
	var keys []xdr.LedgerKey
	add := func(key xdr.LedgerKey) {
		b64, err := xdr.MarshalBase64(key)
		if err != nil || seen[b64] {
			return
		}
		seen[b64] = true
		keys = append(keys, key)
	}
	for _, fp := range footprints {
		for _, key := range fp.ReadOnly {
			if isContractInstanceKey(key) || isContractCodeKey(key) {
				add(key)
			}
		}
		for _, key := range fp.ReadWrite {
			if isContractInstanceKey(key) || isContractCodeKey(key) {
				add(key)
			}
		}
	}
	return keys
}

func isContractInstanceKey(key xdr.LedgerKey) bool {
	return key.Type == xdr.LedgerEntryTypeContractData && key.ContractData != nil &&
		key.ContractData.Key.Type == xdr.ScValTypeScvLedgerKeyContractInstance
}

func isContractCodeKey(key xdr.LedgerKey) bool {
	return key.Type == xdr.LedgerEntryTypeContractCode && key.ContractCode != nil
}

// instanceWasmHash returns the wasm hash an instance entry's executable names, if it runs wasm.
func instanceWasmHash(data xdr.LedgerEntryData) (xdr.Hash, bool) {
	cd, ok := data.GetContractData()
	if !ok {
		return xdr.Hash{}, false
	}
	if cd.Val.Instance == nil {
		return xdr.Hash{}, false
	}
	return cd.Val.Instance.Executable.GetWasmHash()
}

// writeTTLWarnings writes one warning for each entry that has expired or expires within
// warningLedgers of the lookup's latest ledger.
func writeTTLWarnings(warn io.Writer, report TTLReport, passphrase string, warningLedgers int64) {
	network := networkName(passphrase)
	for _, entry := range report.Entries {
		remaining := entry.LiveUntilLedgerSeq - report.LatestLedger
		if !entry.Found {
			fmt.Fprintf(warn, "Warning: could not check the TTL of %s: getLedgerEntries returned no entry for it.\n", ttlEntryLabel(entry.Key))
			continue
		}
		if remaining > warningLedgers {
			continue
		}
		noun, id := ttlTargetParts(entry.Key)
		if noun == "" {
			continue
		}
		if remaining > 0 {
			fmt.Fprintf(warn, "Warning: %s %s expires in %d ledgers (%s at about %ds per ledger); extend it with:\n",
				noun, id, remaining, approximateLedgerDuration(remaining), ledgerCloseSeconds)
		} else {
			fmt.Fprintf(warn, "Warning: %s %s has expired (%d ledgers past its live-until ledger %d); restore and extend it with:\n",
				noun, id, -remaining, entry.LiveUntilLedgerSeq)
		}
		if remaining <= 0 {
			if noun == "contract instance" {
				fmt.Fprintf(warn, "  stellar contract restore --id %s --source YOUR_SIGNING_KEY --network %s\n", id, network)
			} else {
				fmt.Fprintf(warn, "  stellar contract restore --wasm-hash %s --source YOUR_SIGNING_KEY --network %s\n", id, network)
			}
		}
		if noun == "contract instance" {
			fmt.Fprintf(warn, "  stellar contract extend --id %s --ledgers-to-extend %d --source YOUR_SIGNING_KEY --network %s\n", id, extendLedgers, network)
		} else {
			fmt.Fprintf(warn, "  stellar contract extend --wasm-hash %s --ledgers-to-extend %d --source YOUR_SIGNING_KEY --network %s\n", id, extendLedgers, network)
		}
	}
}

// ttlEntryLabel names a requested key for lookup failure messages.
func ttlEntryLabel(key xdr.LedgerKey) string {
	noun, id := ttlTargetParts(key)
	if noun == "" {
		return key.Type.String()
	}
	return noun + " " + id
}

// ttlTargetParts returns the human noun and identifying value for a contract instance or wasm key.
func ttlTargetParts(key xdr.LedgerKey) (string, string) {
	if isContractInstanceKey(key) {
		return "contract instance", contractAddressString(key.ContractData.Contract)
	}
	if isContractCodeKey(key) {
		return "wasm", hex.EncodeToString(key.ContractCode.Hash[:])
	}
	return "", ""
}

// contractAddressString renders a contract ScAddress safely, without panicking on a missing union.
func contractAddressString(a xdr.ScAddress) string {
	if a.Type == xdr.ScAddressTypeScAddressTypeContract && a.ContractId != nil {
		if s, err := a.String(); err == nil {
			return s
		}
	}
	return a.Type.String()
}

// approximateLedgerDuration renders remaining ledgers at about five seconds each, with the two
// largest units. It is an estimate for the warning message only.
func approximateLedgerDuration(ledgers int64) string {
	if ledgers <= 0 {
		return "less than a second"
	}
	if ledgers > math.MaxInt64/ledgerCloseSeconds {
		return "a very long time"
	}
	seconds := ledgers * ledgerCloseSeconds
	if seconds < 60 {
		return strconv.FormatInt(seconds, 10) + "s"
	}
	days := seconds / 86400
	seconds %= 86400
	hours := seconds / 3600
	seconds %= 3600
	minutes := seconds / 60
	seconds %= 60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 && len(parts) < 2 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes > 0 && len(parts) < 2 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", seconds))
	}
	return "about " + strings.Join(parts, " ")
}
