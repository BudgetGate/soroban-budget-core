package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// NetworkCaps are the network's per-transaction resource limits, read from its config settings
// so they follow protocol upgrades and differ correctly between networks.
type NetworkCaps struct {
	ProtocolVersion int
	Passphrase      string           // network passphrase reported by getNetwork
	Ledger          int64            // latest ledger when the limits were read
	Limits          map[string]int64 // by metric name, e.g. "CPUInstructions"
	// DiskReadEntries is TxMaxDiskReadEntries: how many entries a transaction may read from disk
	// (classic entries and archived Soroban entries). It is separate from Limits["ReadEntries"],
	// which is the whole-footprint limit, and is not part of the snapshot.
	DiskReadEntries int64
}

// localNetworkPassphrase is the passphrase of a local stellar/quickstart network, as its README
// documents for --local (github.com/stellar/quickstart, checked 2026-12-20). The Go SDK has no
// constant for it.
const localNetworkPassphrase = "Standalone Network ; February 2017"

// networkName returns the usual name for a known network passphrase, or the passphrase itself.
func networkName(passphrase string) string {
	switch passphrase {
	case network.PublicNetworkPassphrase:
		return "mainnet"
	case network.TestNetworkPassphrase:
		return "testnet"
	case network.FutureNetworkPassphrase:
		return "futurenet"
	case localNetworkPassphrase:
		return "local"
	}
	return passphrase
}

// normalizeNetworkName maps the raw local passphrase to "local", so older snapshots that recorded
// the passphrase compare with new snapshots that record "local".
func normalizeNetworkName(name string) string {
	if name == localNetworkPassphrase {
		return "local"
	}
	return name
}

// Metrics for the two limits that are not snapshot cost metrics: the transaction size (#126) and
// the combined size of contract events and the return value (#127).
const (
	metricTxSize     = "TxSizeBytes"
	metricEventsSize = "EventsSizeBytes"
)

// capSettings are the config settings that hold the per-transaction limits core compares against.
func capSettings() []xdr.ConfigSettingId {
	return []xdr.ConfigSettingId{
		xdr.ConfigSettingIdConfigSettingContractComputeV0,
		xdr.ConfigSettingIdConfigSettingContractLedgerCostV0,
		xdr.ConfigSettingIdConfigSettingContractEventsV0,
		xdr.ConfigSettingIdConfigSettingContractBandwidthV0,
		xdr.ConfigSettingIdConfigSettingContractLedgerCostExtV0,
	}
}

// FetchNetworkCaps reads the per-transaction limits and the protocol version from the RPC.
func FetchNetworkCaps(ctx context.Context, rpcURL string) (NetworkCaps, error) {
	var keys []string
	for _, id := range capSettings() {
		k, err := xdr.MarshalBase64(xdr.LedgerKey{
			Type:          xdr.LedgerEntryTypeConfigSetting,
			ConfigSetting: &xdr.LedgerKeyConfigSetting{ConfigSettingId: id},
		})
		if err != nil {
			return NetworkCaps{}, fmt.Errorf("encode config setting key: %w", err)
		}
		keys = append(keys, k)
	}

	body, err := postJSONRPC(ctx, rpcURL, "getLedgerEntries", map[string]interface{}{"keys": keys})
	if err != nil {
		return NetworkCaps{}, err
	}
	limits, diskReadEntries, ledger, err := parseCapSettings(body)
	if err != nil {
		return NetworkCaps{}, err
	}

	body, err = postJSONRPC(ctx, rpcURL, "getNetwork", nil)
	if err != nil {
		return NetworkCaps{}, err
	}
	protocol, passphrase, err := parseNetworkInfo(body)
	if err != nil {
		return NetworkCaps{}, err
	}

	return NetworkCaps{ProtocolVersion: protocol, Passphrase: passphrase, Ledger: ledger, Limits: limits, DiskReadEntries: diskReadEntries}, nil
}

// limitMetrics is the fixed order metrics are listed in the report and by --show-caps.
var limitMetrics = []string{"CPUInstructions", "ReadBytes", "WriteBytes", "ReadEntries", "WriteEntries"}

// formatLimits returns the Limits line that the report footer and --show-caps print.
func formatLimits(limits map[string]int64) string {
	parts := make([]string, len(limitMetrics))
	for i, metric := range limitMetrics {
		parts[i] = fmt.Sprintf("%s %d", metric, limits[metric])
	}
	return "Limits: " + strings.Join(parts, ", ") + "."
}

// parseCapEntries maps a getLedgerEntries response for capSettings to limits by metric name.
//
// read_entries counts every footprint entry, so its limit is TxMaxFootprintEntries, not
// TxMaxDiskReadEntries; read_bytes is disk read bytes, so its limit is TxMaxDiskReadBytes.
// TxMaxDiskReadEntries is the limit for disk-read entries only; parseCapSettings returns it.
func parseCapEntries(body []byte) (map[string]int64, int64, error) {
	limits, _, ledger, err := parseCapSettings(body)
	return limits, ledger, err
}

// parseCapSettings is parseCapEntries that also returns TxMaxDiskReadEntries, the network's limit
// on entries a transaction reads from disk. A response without it is an error, like any other
// missing limit.
func parseCapSettings(body []byte) (limits map[string]int64, diskReadEntries, ledger int64, err error) {
	var resp struct {
		Result struct {
			Entries []struct {
				XDR string `json:"xdr"`
			} `json:"entries"`
			LatestLedger int64 `json:"latestLedger"`
		} `json:"result"`
		Error *rpcError `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, 0, 0, fmt.Errorf("getLedgerEntries: failed to decode response: %w", err)
	}
	if resp.Error != nil {
		return nil, 0, 0, fmt.Errorf("getLedgerEntries: %w", resp.Error)
	}

	limits = make(map[string]int64)
	for _, e := range resp.Result.Entries {
		var data xdr.LedgerEntryData
		if err := xdr.SafeUnmarshalBase64(e.XDR, &data); err != nil {
			return nil, 0, 0, fmt.Errorf("getLedgerEntries: failed to decode entry XDR: %w", err)
		}
		cs, ok := data.GetConfigSetting()
		if !ok {
			return nil, 0, 0, fmt.Errorf("getLedgerEntries: entry is %s, not a config setting", data.Type)
		}
		switch cs.ConfigSettingId {
		case xdr.ConfigSettingIdConfigSettingContractComputeV0:
			limits["CPUInstructions"] = int64(cs.MustContractCompute().TxMaxInstructions)
		case xdr.ConfigSettingIdConfigSettingContractLedgerCostV0:
			c := cs.MustContractLedgerCost()
			limits["ReadBytes"] = int64(c.TxMaxDiskReadBytes)
			limits["WriteBytes"] = int64(c.TxMaxWriteBytes)
			limits["WriteEntries"] = int64(c.TxMaxWriteLedgerEntries)
			diskReadEntries = int64(c.TxMaxDiskReadEntries)
		case xdr.ConfigSettingIdConfigSettingContractEventsV0:
			limits[metricEventsSize] = int64(cs.MustContractEvents().TxMaxContractEventsSizeBytes)
		case xdr.ConfigSettingIdConfigSettingContractBandwidthV0:
			limits[metricTxSize] = int64(cs.MustContractBandwidth().TxMaxSizeBytes)
		case xdr.ConfigSettingIdConfigSettingContractLedgerCostExtV0:
			limits["ReadEntries"] = int64(cs.MustContractLedgerCostExt().TxMaxFootprintEntries)
		}
	}

	for _, metric := range append(slices.Clone(limitMetrics), metricTxSize, metricEventsSize) {
		if limits[metric] <= 0 {
			return nil, 0, 0, fmt.Errorf("getLedgerEntries: no limit for %s in the network's config settings", metric)
		}
	}
	if diskReadEntries <= 0 {
		return nil, 0, 0, fmt.Errorf("getLedgerEntries: no limit for DiskReadEntries in the network's config settings")
	}
	return limits, diskReadEntries, resp.Result.LatestLedger, nil
}

// parseNetworkInfo reads protocolVersion and passphrase from a getNetwork response.
func parseNetworkInfo(body []byte) (int, string, error) {
	var resp struct {
		Result struct {
			ProtocolVersion int    `json:"protocolVersion"`
			Passphrase      string `json:"passphrase"`
		} `json:"result"`
		Error *rpcError `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, "", fmt.Errorf("getNetwork: failed to decode response: %w", err)
	}
	if resp.Error != nil {
		return 0, "", fmt.Errorf("getNetwork: %w", resp.Error)
	}
	if resp.Result.ProtocolVersion <= 0 {
		return 0, "", fmt.Errorf("getNetwork: response has no protocolVersion")
	}
	if resp.Result.Passphrase == "" {
		return 0, "", fmt.Errorf("getNetwork: response has no passphrase")
	}
	return resp.Result.ProtocolVersion, resp.Result.Passphrase, nil
}
