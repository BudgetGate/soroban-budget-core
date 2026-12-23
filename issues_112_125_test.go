package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Issue #112: --totals sums functions present in both snapshots and marks a metric with a
// missing value as not reported.
func TestTotals(t *testing.T) {
	base := writeTemp(t, "base.json", `{"schema_version":"2.0","functions":[
		{"name":"f","cpu_instructions":100,"read_bytes":10,"write_bytes":5,"read_entries":2,"write_entries":1},
		{"name":"g","cpu_instructions":200,"read_bytes":20,"write_bytes":10,"read_entries":3,"write_entries":2},
		{"name":"removed","cpu_instructions":50,"read_bytes":1,"write_bytes":1,"read_entries":1,"write_entries":1}]}`)
	newSnap := writeTemp(t, "new.json", `{"schema_version":"2.0","functions":[
		{"name":"f","cpu_instructions":150,"read_bytes":20,"write_bytes":5,"read_entries":2,"write_entries":1},
		{"name":"g","cpu_instructions":100,"read_bytes":10,"write_bytes":10,"read_entries":3,"write_entries":2},
		{"name":"added","cpu_instructions":999,"read_bytes":99,"write_bytes":99,"read_entries":9,"write_entries":9}]}`)
	withMissing := writeTemp(t, "missing.json", `{"schema_version":"2.0","functions":[
		{"name":"f","cpu_instructions":150,"read_bytes":20,"write_bytes":5},
		{"name":"g","cpu_instructions":100,"read_bytes":10,"write_bytes":10,"read_entries":3,"write_entries":2}]}`)

	t.Run("sums shared functions and excludes new and removed", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", newSnap, "--cap-warning-pct", "0", "--max-delta-pct", "0", "--totals"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "Totals across 2 functions present in both snapshots (1 new and 1 removed excluded")
		// CPU: 100+200 -> 150+100 = 300 -> 250, delta -50, -16.67%.
		assert.Contains(t, out, "| CPUInstructions | 300 | 250 | -50 | -16.67% |")
		assert.Contains(t, out, "| ReadBytes | 30 | 30 | 0 | 0.00% |")
		assert.Contains(t, out, "| WriteBytes | 15 | 15 | 0 | 0.00% |")
		assert.Contains(t, out, "| WriteEntries | 3 | 3 | 0 | 0.00% |")
		totals := out[strings.Index(out, "Totals across"):]
		assert.Contains(t, totals, "| Metric | Baseline | New | Delta | % Change |\n")
		assert.NotContains(t, totals, "% of Cap |")
	})

	t.Run("missing value is not reported, never a partial sum", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--new", withMissing, "--cap-warning-pct", "0", "--max-delta-pct", "0", "--totals"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "| ReadEntries | n/a | n/a | n/a | n/a |")
		assert.Contains(t, out, "| WriteEntries | n/a | n/a | n/a | n/a |")
		assert.Contains(t, out, "| CPUInstructions | 300 | 250 | -50 | -16.67% |")
	})

	t.Run("totals never change the exit code", func(t *testing.T) {
		for _, want := range []int{exitOK, exitRegression} {
			var plain, withTotals, stderr bytes.Buffer
			args := []string{"--baseline", base, "--new", newSnap, "--cap-warning-pct", "0"}
			if want == exitOK {
				args = append(args, "--max-delta-pct", "0")
			}
			require.Equal(t, want, run(context.Background(), args, strings.NewReader(""), &plain, &stderr))
			stderr.Reset()
			require.Equal(t, want, run(context.Background(), append(args, "--totals"), strings.NewReader(""), &withTotals, &stderr))
			assert.Contains(t, withTotals.String(), "Totals across")
		}
	})
}

// capsTestRPC serves the captured caps for testnet, with a chosen network passphrase and protocol.
func capsTestRPC(t *testing.T, passphrase string, protocol int, ledgerEntries []byte) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			if ledgerEntries == nil {
				w.Write(capturedFile(t, "getledgerentries_config.json"))
			} else {
				w.Write(ledgerEntries)
			}
		case "getNetwork":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": 1,
				"result": map[string]any{"protocolVersion": protocol, "passphrase": passphrase},
			})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

// Issue #123: --cap-warning overrides the cap warning level for one metric.
func TestCapWarningPerMetric(t *testing.T) {
	// CPU 300M is 75% of the 400M limit; WriteEntries 150 is 75% of the 200 limit.
	snap := writeTemp(t, "snap.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":300000000,"read_bytes":10,"write_bytes":5,"read_entries":2,"write_entries":150}]}`)
	rpc := capsTestRPC(t, network.TestNetworkPassphrase, 29, nil)
	defer rpc.Close()

	t.Run("only the overridden metric warns", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{"--baseline", snap, "--new", snap, "--rpc-url", rpc.URL, "--cap-warning", "WriteEntries=50"}
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "| f | WriteEntries | 150 | 150 | 0 | 0.00% | 75.00% | ⚠️ CAP WARNING |")
		assert.Contains(t, out, "| f | CPUInstructions | 300000000 | 300000000 | 0 | 0.00% | 75.00% | ✅ OK |")
		assert.Contains(t, out, "(--cap-warning WriteEntries 50%)")
	})

	t.Run("fail-on-cap-warning respects the per-metric level", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{"--baseline", snap, "--new", snap, "--rpc-url", rpc.URL, "--cap-warning", "WriteEntries=50", "--fail-on-cap-warning"}
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stderr.String(), "1 cap warning(s) and --fail-on-cap-warning is set.")
		assert.Contains(t, stderr.String(), "--cap-warning WriteEntries 50%")
	})

	t.Run("0 turns the warning off for that metric only", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		// At 70%, CPU (75%) warns while WriteEntries is switched off by 0.
		args := []string{"--baseline", snap, "--new", snap, "--rpc-url", rpc.URL, "--cap-warning-pct", "70", "--cap-warning", "WriteEntries=0", "--fail-on-cap-warning"}
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stderr.String(), "f CPUInstructions")
		assert.NotContains(t, stderr.String(), "f WriteEntries")
	})

	t.Run("fail-on-cap-warning is allowed with per-metric levels and no global rule", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{"--baseline", snap, "--new", snap, "--rpc-url", rpc.URL, "--cap-warning-pct", "0", "--cap-warning", "WriteEntries=50", "--fail-on-cap-warning"}
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code, stderr.String())
		assert.NotContains(t, stderr.String(), "needs --cap-warning-pct")
	})

	t.Run("invalid values exit 2", func(t *testing.T) {
		for _, bad := range []string{"Nope=50", "WriteEntries=NaN", "WriteEntries=Inf", "WriteEntries=-1", "WriteEntries", "WriteEntries=abc"} {
			t.Run(bad, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				code := run(context.Background(), []string{"--baseline", snap, "--new", snap, "--cap-warning", bad}, strings.NewReader(""), &stdout, &stderr)
				assert.Equal(t, exitError, code)
				assert.Empty(t, stdout.String())
				if bad == "Nope=50" {
					assert.Contains(t, stderr.String(), "valid metrics: CPUInstructions, ReadBytes, WriteBytes, ReadEntries, WriteEntries")
				}
			})
		}
	})
}

// Issue #124: --caps-rpc-url reads limits from a second network.
func TestCapsRPCURL(t *testing.T) {
	snap := writeTemp(t, "snap.json", `{"schema_version":"2.0","network":"testnet","generated_at":"2026-12-20T00:00:00Z","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":10,"write_bytes":5,"read_entries":2,"write_entries":1}]}`)
	measuring := capsTestRPC(t, network.TestNetworkPassphrase, 29, nil)
	defer measuring.Close()
	mainnet := capsTestRPC(t, network.PublicNetworkPassphrase, 30, nil)
	defer mainnet.Close()

	t.Run("limits come from the second network and the footer names both", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		args := []string{"--baseline", snap, "--new", snap, "--rpc-url", measuring.URL, "--caps-rpc-url", mainnet.URL}
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "% of Cap uses the per-transaction limits from mainnet at protocol 30, ledger 6372492.")
		assert.Contains(t, out, "The costs were measured on testnet.")
	})

	t.Run("failure exits 2, never falls back and redacts the URL", func(t *testing.T) {
		down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer down.Close()
		var stdout, stderr bytes.Buffer
		args := []string{"--baseline", snap, "--new", snap, "--rpc-url", measuring.URL, "--caps-rpc-url", down.URL + "/secret-path?token=s3cret"}
		code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "Error reading network caps from")
		assert.NotContains(t, stderr.String(), "secret-path")
		assert.NotContains(t, stderr.String(), "s3cret")
	})
}

// Issue #125: per-ledger limits are parsed from the captured config response and shown when
// --show-ledger-share is set.
func TestParseLedgerLimits(t *testing.T) {
	_, ledgerLimits, _, err := parseCapEntriesAll(capturedFile(t, "getledgerentries_config.json"))
	require.NoError(t, err)
	assert.Equal(t, map[string]int64{
		"CPUInstructions": 580_000_000,
		"ReadBytes":       400_000,
		"WriteBytes":      297_000,
		"ReadEntries":     2_000,
		"WriteEntries":    2_000,
	}, ledgerLimits)
}

func TestShowLedgerShare(t *testing.T) {
	snap := writeTemp(t, "snap.json", `{"schema_version":"2.0","functions":[
		{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":52,"read_entries":2,"write_entries":1},
		{"name":"g","cpu_instructions":2000,"read_bytes":144,"write_bytes":52,"read_entries":4,"write_entries":0}]}`)
	rpc := capsTestRPC(t, network.TestNetworkPassphrase, 29, nil)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	args := []string{"--baseline", snap, "--new", snap, "--rpc-url", rpc.URL, "--show-ledger-share"}
	code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	out := stdout.String()
	assert.Contains(t, out, "Ledger share (informational; never changes the exit code):")
	assert.Contains(t, out, "Theoretical maximum number of calls in one ledger, for a ledger holding nothing else:")
	assert.Contains(t, out, "| Function | Tightest limit | Used | Limit | % of ledger | Calls per ledger |")
	// g uses 4 of 2000 read entries per ledger = 0.20%, so 500 calls fit.
	assert.Contains(t, out, "| g | ReadEntries | 4 | 2,000 | 0.20% | 500 |")

	// A regression still decides the exit code; the section never changes it.
	regressed := writeTemp(t, "regressed.json", `{"schema_version":"2.0","functions":[
		{"name":"f","cpu_instructions":900000,"read_bytes":144,"write_bytes":52,"read_entries":2,"write_entries":1},
		{"name":"g","cpu_instructions":2000,"read_bytes":144,"write_bytes":52,"read_entries":4,"write_entries":0}]}`)
	stdout.Reset()
	stderr.Reset()
	code = run(context.Background(), []string{"--baseline", snap, "--new", regressed, "--rpc-url", rpc.URL, "--show-ledger-share"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitRegression, code)
	assert.Contains(t, stdout.String(), "Ledger share")
}

func TestFormatLedgerShare_EdgeCases(t *testing.T) {
	_, ok := FormatLedgerShare([]FunctionCost{{Name: "f"}}, map[string]int64{})
	assert.False(t, ok)

	limits := map[string]int64{"CPUInstructions": 1000, "ReadBytes": 500}
	out, ok := FormatLedgerShare([]FunctionCost{
		{Name: "zero", CPUInstructions: 0, ReadBytes: 0},
		{Name: "nil_entries", CPUInstructions: 0},
	}, limits)
	require.True(t, ok)
	assert.Contains(t, out, "| zero | CPUInstructions | 0 | 1,000 | 0.00% | unlimited |")

	outNA, ok := FormatLedgerShare([]FunctionCost{{Name: "na"}}, map[string]int64{"ReadEntries": 100})
	require.True(t, ok)
	assert.Contains(t, outNA, "| na | n/a | n/a | n/a | n/a | n/a |")
}

func TestFetchNetworkCaps_Errors(t *testing.T) {
	_, err := FetchNetworkCaps(context.Background(), "http://127.0.0.1:1")
	require.Error(t, err)

	badNet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "getLedgerEntries" {
			_, _ = w.Write(capturedFile(t, "getledgerentries_config.json"))
			return
		}
		_, _ = w.Write([]byte(`{"error":{"code":-32600,"message":"bad"}}`))
	}))
	defer badNet.Close()
	_, err = FetchNetworkCaps(context.Background(), badNet.URL)
	require.Error(t, err)

	goodNet := capsTestRPC(t, network.TestNetworkPassphrase, 29, nil)
	defer goodNet.Close()
	caps, err := FetchNetworkCaps(context.Background(), goodNet.URL)
	require.NoError(t, err)
	assert.Equal(t, 29, caps.ProtocolVersion)
	assert.Equal(t, int64(200), caps.DiskReadEntries)
}

func TestDryRunHelpers_EdgeCases(t *testing.T) {
	assert.Equal(t, "", upperFirst(""))
	assert.Equal(t, "Abc", upperFirst("abc"))
	require.Error(t, validRPCURL("ftp://example.com"))

	_, err := fixtureSourceAddress(FixtureEntry{Name: "bad", XDR: "not-valid-base64"})
	require.Error(t, err)

	feeBump, err := xdr.MarshalBase64(xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTxV0,
		V0:   &xdr.TransactionV0Envelope{},
	})
	require.NoError(t, err)
	_, err = fixtureSourceAddress(FixtureEntry{Name: "feebump", XDR: feeBump})
	require.Error(t, err)

	var b strings.Builder
	dryRunThresholdLines(&b, Thresholds{
		CapWarningByMetric: map[string]float64{"CPUInstructions": 50},
		MaxIncrease:        map[string]int64{},
	}, true)
	assert.Contains(t, b.String(), "--cap-warning CPUInstructions: 50")
}
