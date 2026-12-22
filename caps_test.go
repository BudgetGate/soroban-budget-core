package main

import (
	"context"
	"encoding/json"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

// testnetCaps returns the per-transaction limits in testdata/getledgerentries_config.json,
// captured from soroban-testnet at protocol 29.
func testnetCaps() map[string]int64 {
	return map[string]int64{
		"CPUInstructions": 400_000_000,
		"ReadBytes":       200_000,
		"WriteBytes":      132_096,
		"ReadEntries":     400,
		"WriteEntries":    200,
		"TxSizeBytes":     132_096,
		"EventsSizeBytes": 16_384,
	}
}

func TestParseCapEntries(t *testing.T) {
	limits, ledger, err := parseCapEntries(capturedFile(t, "getledgerentries_config.json"))
	require.NoError(t, err)
	assert.Equal(t, testnetCaps(), limits)
	assert.Equal(t, int64(6372492), ledger)
}

func TestParseCapSettings_DiskReadEntries(t *testing.T) {
	limits, diskReadEntries, ledger, err := parseCapSettings(capturedFile(t, "getledgerentries_config.json"))
	require.NoError(t, err)
	assert.Equal(t, testnetCaps(), limits, "the disk-read limit is not one of the footprint limits")
	assert.Equal(t, int64(200), diskReadEntries)
	assert.Equal(t, int64(6372492), ledger)
}

func TestParseCapSettings_NoDiskReadLimit(t *testing.T) {
	var captured map[string]interface{}
	require.NoError(t, json.Unmarshal(capturedFile(t, "getledgerentries_config.json"), &captured))
	entries := captured["result"].(map[string]interface{})["entries"].([]interface{})
	for _, e := range entries {
		entry := e.(map[string]interface{})
		var data xdr.LedgerEntryData
		require.NoError(t, xdr.SafeUnmarshalBase64(entry["xdr"].(string), &data))
		if cs, ok := data.GetConfigSetting(); ok && cs.ConfigSettingId == xdr.ConfigSettingIdConfigSettingContractLedgerCostV0 {
			cs.ContractLedgerCost.TxMaxDiskReadEntries = 0
			data.ConfigSetting = &cs
			encoded, err := xdr.MarshalBase64(data)
			require.NoError(t, err)
			entry["xdr"] = encoded
		}
	}
	body, err := json.Marshal(captured)
	require.NoError(t, err)
	_, _, _, err = parseCapSettings(body)
	assert.ErrorContains(t, err, "no limit for DiskReadEntries")
}

func TestParseCapEntries_Errors(t *testing.T) {
	// Drop the footprint-entries setting from the captured response.
	var captured map[string]interface{}
	require.NoError(t, json.Unmarshal(capturedFile(t, "getledgerentries_config.json"), &captured))
	result := captured["result"].(map[string]interface{})
	result["entries"] = result["entries"].([]interface{})[:2]
	missingExt, err := json.Marshal(captured)
	require.NoError(t, err)

	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "setting missing", body: string(missingExt), wantErr: "no limit for ReadEntries"},
		{name: "no entries", body: `{"jsonrpc":"2.0","id":1,"result":{"entries":[],"latestLedger":1}}`, wantErr: "no limit for CPUInstructions"},
		{name: "JSON-RPC error", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid key"}}`, wantErr: "rpc returned error: -32602 invalid key"},
		{name: "bad entry XDR", body: `{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"not-xdr"}]}}`, wantErr: "failed to decode entry XDR"},
		{name: "not JSON", body: `<html>`, wantErr: "failed to decode response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := parseCapEntries([]byte(tt.body))
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestParseNetworkInfo(t *testing.T) {
	tests := []struct {
		name           string
		body           func(t *testing.T) []byte
		wantProtocol   int
		wantPassphrase string
		wantErr        string
	}{
		{name: "captured getNetwork", body: func(t *testing.T) []byte { return capturedFile(t, "getnetwork.json") }, wantProtocol: 29, wantPassphrase: "Test SDF Network ; September 2015"},
		{name: "no protocolVersion", body: func(t *testing.T) []byte { return []byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"x"}}`) }, wantErr: "no protocolVersion"},
		{name: "no passphrase", body: func(t *testing.T) []byte { return []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":29}}`) }, wantErr: "no passphrase"},
		{name: "JSON-RPC error", body: func(t *testing.T) []byte {
			return []byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`)
		}, wantErr: "-32601 method not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			protocol, passphrase, err := parseNetworkInfo(tt.body(t))
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantProtocol, protocol)
			assert.Equal(t, tt.wantPassphrase, passphrase)
		})
	}
}

func TestNetworkName(t *testing.T) {
	tests := []struct {
		passphrase string
		want       string
	}{
		{"Test SDF Network ; September 2015", "testnet"},
		{"Public Global Stellar Network ; September 2015", "mainnet"},
		{"Test SDF Future Network ; October 2022", "futurenet"},
		{"Standalone Network ; February 2017", "local"},
		{"Some Private Network", "Some Private Network"}, // unknown: kept as-is
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, networkName(tt.passphrase))
		})
	}
}

func TestFetchNetworkCaps(t *testing.T) {
	ok := paddingRPC(t, 1000, 50000)
	defer ok.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer down.Close()

	caps, err := FetchNetworkCaps(context.Background(), ok.URL)
	require.NoError(t, err)
	assert.Equal(t, testnetCaps(), caps.Limits)
	assert.Equal(t, 29, caps.ProtocolVersion)
	assert.Equal(t, "Test SDF Network ; September 2015", caps.Passphrase)
	assert.Equal(t, int64(6372492), caps.Ledger)

	_, err = FetchNetworkCaps(context.Background(), down.URL)
	assert.ErrorContains(t, err, "getLedgerEntries: rpc returned HTTP 503")
}

func TestPctOfNetworkCap(t *testing.T) {
	tests := []struct {
		name string
		fn   FunctionCost
		caps map[string]int64
		want float64
	}{
		// The real transfer_to_contract costs: write entries (2 of 200) are the closest to their cap.
		{name: "highest share wins", fn: FunctionCost{CPUInstructions: 218663, ReadBytes: 144, WriteBytes: 368, ReadEntries: int64Ptr(3), WriteEntries: int64Ptr(2)}, caps: testnetCaps(), want: 1.0},
		{name: "entry counts missing", fn: FunctionCost{CPUInstructions: 200_000_000, ReadBytes: 144}, caps: testnetCaps(), want: 50},
		{name: "no caps", fn: FunctionCost{CPUInstructions: 1000}, caps: nil, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.InDelta(t, tt.want, pctOfNetworkCap(tt.fn, tt.caps), 1e-9)
		})
	}
}

func FuzzParseCapEntries(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _, _ = parseCapEntries(data)
	})
}

func FuzzParseNetworkInfo(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _, _ = parseNetworkInfo(data)
	})
}
