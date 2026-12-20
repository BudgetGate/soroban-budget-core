package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testContractAddress returns the native-asset contract address and ID use by testdata.
func testContractAddress(t *testing.T) xdr.ScAddress {
	t.Helper()
	raw, err := strkey.Decode(strkey.VersionByteContract, "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC")
	require.NoError(t, err)
	var id xdr.ContractId
	copy(id[:], raw)
	return xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &id}
}

func testAccountID(t *testing.T, address string) xdr.AccountId {
	t.Helper()
	id, err := xdr.AddressToAccountId(address)
	require.NoError(t, err)
	return id
}

func fpVec(vals ...xdr.ScVal) **xdr.ScVec {
	v := xdr.ScVec(vals)
	p := &v
	return &p
}

func fpMap(entries ...xdr.ScMapEntry) **xdr.ScMap {
	m := xdr.ScMap(entries)
	p := &m
	return &p
}

// capturedFootprintRPC answers simulations with the named captured simulation's transactionData,
// replacing its declared instructions with actual + instructionLeeway so the two-leeway
// measurement works, and answers the cap and network lookups from captured testnet responses.
func capturedFootprintRPC(t *testing.T, fixture string, actual int64) *httptest.Server {
	t.Helper()
	var captured SimulateTransactionResponse
	require.NoError(t, json.Unmarshal(capturedResponse(t, fixture), &captured))
	var base xdr.SorobanTransactionData
	require.NoError(t, xdr.SafeUnmarshalBase64(captured.Result.TransactionData, &base))

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.Write(capturedFile(t, "getversioninfo_testnet.json"))
		case "simulateTransaction":
			data := base
			data.Resources.Instructions = xdr.Uint32(actual + req.Params.ResourceConfig.InstructionLeeway)
			b64, err := xdr.MarshalBase64(data)
			assert.NoError(t, err)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":1}}`, b64)
		default:
			t.Errorf("unexpected method %s", req.Method)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func TestRun_ShowFootprint(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "balance_check", "fixture_id": "t", "xdr": "AAAA"}]`)
	ts := capturedFootprintRPC(t, "balance_check", 91406)

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--show-footprint"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	out := stdout.String()
	assert.Contains(t, out, "Footprint of each measured call (from the simulation's transactionData):")
	assert.Contains(t, out, "| Function | Access | Entry |")
	assert.Contains(t, out, "| balance_check | read-only | account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ |")
	assert.Contains(t, out, "| balance_check | read-only | contract instance CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC |")
	assert.Greater(t, strings.Index(out, "Footprint of each measured call"), strings.Index(out, "| Function | Metric |"), "the footprint section follows the table")
	assert.NotContains(t, stderr.String(), "Footprint")

	t.Run("without the flag no footprint section appears", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.NotContains(t, stdout.String(), "Footprint of each measured call")
	})

	t.Run("needs a fixture", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--new", base, "--show-footprint"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Contains(t, stderr.String(), "--show-footprint needs --fixture.")
		assert.Empty(t, stdout.String())
	})
}

func TestRun_ShowFootprintReadWriteEntries(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer_to_contract", "fixture_id": "t", "xdr": "AAAA"}]`)
	ts := capturedFootprintRPC(t, "transfer_to_contract", 218663)

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--show-footprint"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	out := stdout.String()
	assert.Contains(t, out, "| transfer_to_contract | read-only | contract instance CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC |")
	assert.Contains(t, out, "| transfer_to_contract | read-write | account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ |")
	assert.Contains(t, out, `| transfer_to_contract | read-write | contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key \[symbol("Balance"), CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC\] |`)
}

func TestFormatFootprints(t *testing.T) {
	contract := testContractAddress(t)
	account := testAccountID(t, "GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	other := testAccountID(t, "GBVZRWY5DEIPOTTUW2MYNC4KKNLA5SETWLADZZVIJSWP5Z3RJP3VX7J5")
	var hash xdr.Hash
	hash[0] = 0xab
	pool := xdr.PoolId{}
	pool[1] = 0xcd
	asset := xdr.TrustLineAsset{Type: xdr.AssetTypeAssetTypeCreditAlphanum4, AlphaNum4: &xdr.AlphaNum4{
		AssetCode: [4]byte{'U', 'S', 'D', 0}, Issuer: other,
	}}
	longA := "key|" + strings.Repeat("a", 100) + "-one"
	longB := "key|" + strings.Repeat("a", 100) + "-two"
	contractData := func(key xdr.ScVal, durability xdr.ContractDataDurability) xdr.LedgerKey {
		return xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractData, ContractData: &xdr.LedgerKeyContractData{
			Contract: contract, Key: key, Durability: durability,
		}}
	}

	tests := []struct {
		name string
		key  xdr.LedgerKey
		want string
	}{
		{name: "account", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount, Account: &xdr.LedgerKeyAccount{AccountId: account}},
			want: "account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ"},
		{name: "trustline", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline, TrustLine: &xdr.LedgerKeyTrustLine{AccountId: account, Asset: asset}},
			want: "trustline GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ asset credit_alphanum4/USD/GBVZRWY5DEIPOTTUW2MYNC4KKNLA5SETWLADZZVIJSWP5Z3RJP3VX7J5"},
		{name: "trustline pool share", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline, TrustLine: &xdr.LedgerKeyTrustLine{AccountId: account, Asset: xdr.TrustLineAsset{Type: xdr.AssetTypeAssetTypePoolShare, LiquidityPoolId: &pool}}},
			want: "trustline GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ asset liquidity pool share 00cd" + strings.Repeat("00", 30)},
		{name: "contract code", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode, ContractCode: &xdr.LedgerKeyContractCode{Hash: hash}},
			want: "contract code ab" + strings.Repeat("00", 31)},
		{name: "contract instance", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance}, xdr.ContractDataDurabilityPersistent),
			want: "contract instance CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"},
		{name: "contract data symbol", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: ptr(xdr.ScSymbol("Balance"))}, xdr.ContractDataDurabilityTemporary),
			want: `contract data (temporary) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key symbol("Balance")`},
		{name: "contract data string", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvString, Str: ptr(xdr.ScString("a|b<script>"))}, xdr.ContractDataDurabilityPersistent),
			want: `contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key "a|b<script>"`},
		{name: "contract data bool", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvBool, B: ptr(true)}, xdr.ContractDataDurabilityPersistent),
			want: `contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key true`},
		{name: "contract data void", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvVoid}, xdr.ContractDataDurabilityPersistent),
			want: `contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key void`},
		{name: "contract data numbers", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: fpVec(
			xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: ptr(xdr.Uint32(1))},
			xdr.ScVal{Type: xdr.ScValTypeScvI32, I32: ptr(xdr.Int32(-2))},
			xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: ptr(xdr.Uint64(3))},
			xdr.ScVal{Type: xdr.ScValTypeScvI64, I64: ptr(xdr.Int64(-4))},
			xdr.ScVal{Type: xdr.ScValTypeScvTimepoint, Timepoint: ptr(xdr.TimePoint(5))},
			xdr.ScVal{Type: xdr.ScValTypeScvDuration, Duration: ptr(xdr.Duration(6))},
			xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: ptr(xdr.ScBytes{0xde, 0xad})},
		)}, xdr.ContractDataDurabilityPersistent),
			want: `contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key [1, -2, 3, -4, 5, 6, bytes(dead)]`},
		{name: "contract data map", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: fpMap(xdr.ScMapEntry{
			Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: ptr(xdr.ScSymbol("K"))},
			Val: xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &contract},
		})}, xdr.ContractDataDurabilityPersistent),
			want: `contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key {symbol("K"): CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC}`},
		{name: "contract data nested depth", key: contractData(xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: fpVec(
			xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: fpVec(
				xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: fpVec(
					xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: fpVec(
						xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: fpVec(
							xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: ptr(xdr.Uint32(9))},
						)},
					)},
				)},
			)},
		)}, xdr.ContractDataDurabilityPersistent),
			want: `contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key [[[[[…]]]]]`},
		{name: "account data", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeData, Data: &xdr.LedgerKeyData{AccountId: account, DataName: "name"}},
			want: `account data GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ name "name"`},
		{name: "offer", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeOffer, Offer: &xdr.LedgerKeyOffer{SellerId: account, OfferId: 7}},
			want: "offer 7 of GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ"},
		{name: "liquidity pool", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeLiquidityPool, LiquidityPool: &xdr.LedgerKeyLiquidityPool{LiquidityPoolId: pool}},
			want: "liquidity pool 00cd" + strings.Repeat("00", 30)},
		{name: "ttl", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeTtl, Ttl: &xdr.LedgerKeyTtl{KeyHash: hash}},
			want: "ttl of ab" + strings.Repeat("00", 31)},
		{name: "config setting", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeConfigSetting, ConfigSetting: &xdr.LedgerKeyConfigSetting{ConfigSettingId: xdr.ConfigSettingIdConfigSettingContractComputeV0}},
			want: "config setting ContractComputeV0"},
		{name: "fallback", key: xdr.LedgerKey{Type: xdr.LedgerEntryTypeClaimableBalance},
			want: "ledger entry (LedgerEntryTypeClaimableBalance)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, describeLedgerKey(tt.key))
		})
	}

	t.Run("escapes entries and names, and shortens long keys unambiguously", func(t *testing.T) {
		out := FormatFootprints([]FunctionFootprint{
			{Name: "a|b", Footprint: Footprint{ReadOnly: []xdr.LedgerKey{contractData(
				xdr.ScVal{Type: xdr.ScValTypeScvString, Str: ptr(xdr.ScString("x|y<script>"))},
				xdr.ContractDataDurabilityPersistent)}}},
			{Name: "long", Footprint: Footprint{ReadWrite: []xdr.LedgerKey{
				contractData(xdr.ScVal{Type: xdr.ScValTypeScvString, Str: ptr(xdr.ScString(longA))}, xdr.ContractDataDurabilityPersistent),
				contractData(xdr.ScVal{Type: xdr.ScValTypeScvString, Str: ptr(xdr.ScString(longB))}, xdr.ContractDataDurabilityPersistent),
			}}},
			{Name: "empty"},
		})
		assert.Contains(t, out, `| a\|b | read-only | contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key "x\|y&lt;script&gt;" |`)
		assert.NotContains(t, out, "<script>")
		lines := strings.Split(out, "\n")
		var shortened []string
		for _, line := range lines {
			if strings.HasPrefix(line, "| long | read-write |") {
				shortened = append(shortened, line)
			}
		}
		require.Len(t, shortened, 2)
		assert.NotEqual(t, shortened[0], shortened[1], "keys with the same prefix stay distinguishable")
		for _, line := range shortened {
			assert.LessOrEqual(t, len([]rune(line)), 220)
		}
		assert.Contains(t, out, "| empty | — | none |")
	})
}

// TestFormatFootprints_Descriptions covers the remaining address, nil and fallback paths.
func TestFormatFootprints_Descriptions(t *testing.T) {
	assert.Equal(t, "ScAddressTypeScAddressTypeAccount", formatScAddress(xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount}))
	assert.Equal(t, "ScAddressTypeScAddressTypeContract", formatScAddress(xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract}))
	assert.Equal(t, "ScAddressTypeScAddressTypeLiquidityPool", formatScAddress(xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeLiquidityPool}))
	assert.Equal(t, xdr.ContractDataDurability(9).String(), formatDurability(xdr.ContractDataDurability(9)))
	assert.Equal(t, "liquidity pool share", formatTrustLineAsset(xdr.TrustLineAsset{Type: xdr.AssetTypeAssetTypePoolShare}))
	assert.Equal(t, xdr.ScValType(99).String(), formatKeyScVal(xdr.ScVal{Type: 99}, 0))
	assert.Equal(t, "ScValTypeScvU32", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvU32}, 0))
	assert.Equal(t, "ScValTypeScvVec", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvVec}, 0))
	assert.Equal(t, "ScValTypeScvMap", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvMap}, 0))
	assert.Equal(t, "ledger entry (LedgerEntryTypeAccount)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeAccount}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeTrustline)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeTrustline}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeContractData)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractData}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeContractCode)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeData)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeData}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeOffer)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeOffer}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeLiquidityPool)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeLiquidityPool}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeConfigSetting)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeConfigSetting}))
	assert.Equal(t, "ledger entry (LedgerEntryTypeTtl)", describeLedgerKey(xdr.LedgerKey{Type: xdr.LedgerEntryTypeTtl}))
	assert.Equal(t, "ScValTypeScvAddress", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvAddress}, 0))
	assert.Equal(t, "ScValTypeScvBool", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvBool}, 0))
	assert.Equal(t, "ScValTypeScvString", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvString}, 0))
	assert.Equal(t, "ScValTypeScvSymbol", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvSymbol}, 0))
	assert.Equal(t, "ScValTypeScvBytes", formatKeyScVal(xdr.ScVal{Type: xdr.ScValTypeScvBytes}, 0))
}

// TestParseTransactionData_Footprints checks that the footprint kept with the counts is the
// transactionData's footprint for the captured testnet responses.
func TestParseTransactionData_Footprints(t *testing.T) {
	tests := []struct {
		fixture   string
		readOnly  int
		readWrite int
		contains  []string
	}{
		{fixture: "balance_check", readOnly: 2, contains: []string{
			"account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ",
			"contract instance CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC",
		}},
		{fixture: "transfer_to_contract", readOnly: 1, readWrite: 2, contains: []string{
			"contract instance CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC",
			`contract data (persistent) on CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC key \[symbol("Balance"), CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC\]`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			res, err := ParseTransactionData(capturedTxData(t, tt.fixture))
			require.NoError(t, err)
			assert.Len(t, res.Footprint.ReadOnly, tt.readOnly)
			assert.Len(t, res.Footprint.ReadWrite, tt.readWrite)
			var b bytes.Buffer
			rows := FormatFootprints([]FunctionFootprint{{Name: tt.fixture, Footprint: res.Footprint}})
			b.WriteString(rows)
			for _, want := range tt.contains {
				assert.Contains(t, b.String(), want)
			}
		})
	}
}
