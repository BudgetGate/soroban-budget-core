package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runSD(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestDoctorPassesAgainstHealthyRPC(t *testing.T) {
	ts := paddingRPC(t, 91406, 50000)
	defer ts.Close()
	secretURL := ts.URL + "/SECRET-API-KEY?token=SECRET"
	code, out, errOut := runSD(t, "doctor", "--rpc-url", secretURL)
	require.Equal(t, exitOK, code, errOut)
	for _, want := range []string{
		"[PASS] RPC reachable: http://" + strings.TrimPrefix(ts.URL, "http://"),
		"[PASS] Methods served: getNetwork, getLedgerEntries, simulateTransaction",
		"[PASS] Network and protocol: testnet, protocol 29",
		"[PASS] Limits readable: protocol 29, ledger 6372492; Limits: CPUInstructions 400000000",
		"[SKIP] Fixture checks: no --fixture given",
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "SECRET")
	assert.NotContains(t, errOut, "SECRET")
}

func TestDoctorFailuresDoNotStopOtherChecks(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "simulateTransaction":
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`))
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		default:
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		}
	}))
	defer ts.Close()
	code, out, _ := runSD(t, "doctor", "--rpc-url", ts.URL)
	assert.Equal(t, exitError, code)
	assert.Contains(t, out, "[PASS] RPC reachable")
	assert.Contains(t, out, "[FAIL] Methods not served")
	assert.Contains(t, out, "simulateTransaction")
	assert.Contains(t, out, "advice:")
	assert.Contains(t, out, "[PASS] Limits readable", "limits check still runs after earlier failures")
}

func TestDoctorFixtureChecks(t *testing.T) {
	var checkContract atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Keys []string `json:"keys"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "simulateTransaction":
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		case "getLedgerEntries":
			if len(req.Params.Keys) == 1 {
				var key xdr.LedgerKey
				require.NoError(t, xdr.SafeUnmarshalBase64(req.Params.Keys[0], &key))
				if key.Type == xdr.LedgerEntryTypeContractData && checkContract.Load() {
					w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"entries":[],"latestLedger":1}}`))
					return
				}
				w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"AAAA"}],"latestLedger":1}}`))
				return
			}
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		default:
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		}
	}))
	defer ts.Close()

	code, out, errOut := runSD(t, "doctor", "--rpc-url", ts.URL, "--fixture", "testdata/fixture.json")
	require.Equal(t, exitOK, code, errOut+out)
	assert.Contains(t, out, "[PASS] Fixture source account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ exists")
	assert.Contains(t, out, "[PASS] Fixture contract CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC exists")

	// A missing contract fails while the account check still passes.
	checkContract.Store(true)
	code, out, _ = runSD(t, "doctor", "--rpc-url", ts.URL, "--fixture", "testdata/fixture.json")
	assert.Equal(t, exitError, code)
	assert.Contains(t, out, "[FAIL] Fixture contract CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC: not found on the network")
	assert.Contains(t, out, "[PASS] Fixture source account", "account check still passes")
}

func TestDoctorBadFixtureEntryIsReported(t *testing.T) {
	ts := paddingRPC(t, 91406, 50000)
	defer ts.Close()
	fixture := `[{"name":"broken","fixture_id":"b","xdr":"AAAA"}]`
	path := filepath.Join(t.TempDir(), "bad.json")
	require.NoError(t, os.WriteFile(path, []byte(fixture), 0o644))
	code, out, _ := runSD(t, "doctor", "--rpc-url", ts.URL, "--fixture", path)
	assert.Equal(t, exitError, code)
	assert.Contains(t, out, "[FAIL] Fixture entry broken: cannot decode the transaction envelope")
}

func TestDoctorUsage(t *testing.T) {
	code, out, _ := runSD(t, "doctor", "--help")
	assert.Equal(t, exitOK, code)
	assert.Contains(t, out, "doctor")
	code, _, errOut := runSD(t, "doctor", "--rpc-url", "not a url")
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "absolute http(s) URL")
}

func TestRateLimiterUsesFakeClock(t *testing.T) {
	now := int64(0)
	var delays []int64
	l := &rateLimiter{
		interval: 100 * time.Millisecond,
		now:      func() time.Time { return time.Unix(0, now) },
		sleep: func(_ context.Context, d time.Duration) error {
			delays = append(delays, int64(d))
			now += int64(d)
			return nil
		},
	}
	ctx := context.Background()
	require.NoError(t, l.wait(ctx))
	assert.Empty(t, delays, "the first request is not delayed")
	require.NoError(t, l.wait(ctx))
	require.NoError(t, l.wait(ctx))
	assert.Equal(t, []int64{int64(100 * time.Millisecond), int64(100 * time.Millisecond)}, delays)
}

func TestRateLimiterRespectsCancellation(t *testing.T) {
	now := int64(0)
	l := &rateLimiter{
		interval: time.Hour,
		now:      func() time.Time { return time.Unix(0, now) },
		sleep: func(ctx context.Context, _ time.Duration) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	require.NoError(t, l.wait(context.Background()))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		cancel()
	}()
	start := time.Now()
	assert.ErrorIs(t, l.wait(ctx), context.Canceled)
	assert.Less(t, time.Since(start), time.Second)
}

func TestRateLimitIntegrationShortInterval(t *testing.T) {
	var count atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Write(capturedFile(t, "getnetwork.json"))
	}))
	defer ts.Close()
	ctx := withRateLimiter(context.Background(), newRateLimiter(50)) // 20ms apart
	start := time.Now()
	for i := 0; i < 3; i++ {
		_, err := postJSONRPC(ctx, ts.URL, "getNetwork", nil)
		require.NoError(t, err)
	}
	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, 30*time.Millisecond, "two waits of about 20ms")
	assert.Less(t, elapsed, time.Second, "stays fast")
	assert.Equal(t, int32(3), count.Load())
}

func TestRPCRPSFlagValidation(t *testing.T) {
	for _, bad := range []string{"-1", "NaN", "Inf", "+Inf"} {
		t.Run(bad, func(t *testing.T) {
			code, out, errOut := runSD(t, "--baseline", "testdata/snapshot_testnet.json", "--new", "testdata/snapshot_testnet.json", "--cap-warning-pct", "0", "--rpc-rps", bad)
			assert.Equal(t, exitError, code)
			assert.Empty(t, out)
			assert.Contains(t, errOut, "--rpc-rps")
		})
	}
	code, _, errOut := runSD(t, "--baseline", "testdata/snapshot_testnet.json", "--new", "testdata/snapshot_testnet.json", "--cap-warning-pct", "0", "--rpc-rps", "0.5")
	assert.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Limiting RPC requests to 0.5 per second.")
}

func TestFallbackInvalidURL(t *testing.T) {
	code, _, errOut := runSD(t, "--baseline", "testdata/snapshot_testnet.json", "--new", "testdata/snapshot_testnet.json", "--fallback-rpc-url", "not-a-url")
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "--fallback-rpc-url must be an absolute http(s) URL.")
}

func TestFallbackUsedWhenPrimaryIsDown(t *testing.T) {
	working := paddingRPC(t, 91406, 50000)
	defer working.Close()
	down := "http://127.0.0.1:1/rpc"
	code, out, errOut := runSD(t, "--baseline", "testdata/snapshot_testnet.json", "--new", "testdata/snapshot_testnet.json", "--rpc-url", down, "--fallback-rpc-url", working.URL)
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Using fallback RPC http://"+strings.TrimPrefix(working.URL, "http://"))
	assert.Contains(t, out, "% of Cap uses the network's per-transaction limits at protocol 29")
}

func TestFallbackOnDifferentNetworkIsRejected(t *testing.T) {
	var fallbackHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		default: // simulateTransaction: the provider is unusable
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer primary.Close()
	mainnet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if req.Method == "getNetwork" {
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Public Global Stellar Network ; September 2015","protocolVersion":29}}`))
			return
		}
		w.Write(capturedFile(t, "getledgerentries_config.json"))
	}))
	defer mainnet.Close()
	code, _, errOut := runSD(t, "--baseline", "testdata/snapshot_testnet.json", "--fixture", "testdata/fixture.json", "--rpc-url", primary.URL, "--fallback-rpc-url", mainnet.URL)
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "serves mainnet, not testnet; not using it")
	assert.Equal(t, int32(1), fallbackHits.Load(), "only getNetwork is asked of the wrong-network fallback")
}

func TestFallbackRestartsMeasurementFromFirstCall(t *testing.T) {
	var primarySims atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "simulateTransaction":
			primarySims.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer primary.Close()
	fallback := fixtureRPC(t, 91406, 50000, nil, nil)
	defer fallback.Close()
	outDir := t.TempDir()
	outPath := filepath.Join(outDir, "snap.json")
	code, _, errOut := runSD(t, "--fixture", "testdata/fixture.json", "--rpc-url", primary.URL, "--fallback-rpc-url", fallback.URL, "--output-json", outPath, "--ttl-warning-ledgers", "0")
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, errOut, "Restarting measurement from the first call via")
	assert.GreaterOrEqual(t, primarySims.Load(), int32(1))
	snap, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var got Snapshot
	require.NoError(t, json.Unmarshal(snap, &got))
	require.Len(t, got.Functions, 2, "both calls were measured on the fallback")
	assert.Equal(t, "balance_check", got.Functions[0].Name)
	assert.Equal(t, "transfer_to_contract", got.Functions[1].Name)
	assert.Equal(t, int64(91406), got.Functions[0].CPUInstructions)
}

func TestSimulationErrorNeverTriggersFallback(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"error":"HostError: Error(Storage, MissingValue)","events":[]}}`))
		}
	}))
	defer primary.Close()
	var fallbackHits atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer fallback.Close()
	code, _, errOut := runSD(t, "--baseline", "testdata/snapshot_testnet.json", "--fixture", "testdata/fixture.json", "--rpc-url", primary.URL, "--fallback-rpc-url", fallback.URL, "--keep-going", "--ttl-warning-ledgers", "0")
	assert.Equal(t, exitError, code)
	assert.Contains(t, errOut, "HostError")
	assert.Equal(t, int32(0), fallbackHits.Load(), "a contract simulation error is a result, not a reason to switch provider")
}

func TestLocalNetwork(t *testing.T) {
	assert.Equal(t, "local", networkName(localNetworkPassphrase))
	assert.Equal(t, "local", normalizeNetworkName(localNetworkPassphrase))
	assert.Equal(t, localNetworkPassphrase, "Standalone Network ; February 2017")

	// A fixture run on a local network records "local".
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getNetwork":
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Standalone Network ; February 2017","protocolVersion":29}}`))
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		default:
			pad := req.Params.ResourceConfig.InstructionLeeway
			if pad < 50000 {
				pad = 50000
			}
			txData := xdr.SorobanTransactionData{Resources: xdr.SorobanResources{Instructions: xdr.Uint32(1000 + pad), DiskReadBytes: 144, WriteBytes: 52}}
			b64, err := xdr.MarshalBase64(txData)
			require.NoError(t, err)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":1}}`, b64)
		}
	}))
	defer ts.Close()
	outPath := filepath.Join(t.TempDir(), "snap.json")
	code, _, errOut := runSD(t, "--fixture", "testdata/fixture.json", "--rpc-url", ts.URL, "--expect-network", "local", "--output-json", outPath, "--ttl-warning-ledgers", "0")
	require.Equal(t, exitOK, code, errOut)
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var snap Snapshot
	require.NoError(t, json.Unmarshal(data, &snap))
	assert.Equal(t, "local", snap.Network)

	// An old snapshot holding the raw local passphrase compares with a new "local" snapshot
	// instead of showing every function as new.
	dir := t.TempDir()
	oldSnap := `{"schema_version":"2.0","network":"Standalone Network ; February 2017","generated_at":"2025-01-01T00:00:00Z","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0}]}`
	newSnap := `{"schema_version":"2.0","network":"local","generated_at":"2026-01-01T00:00:00Z","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":1,"write_bytes":2,"read_entries":1,"write_entries":0}]}`
	oldPath := filepath.Join(dir, "old.json")
	newPath := filepath.Join(dir, "new.json")
	require.NoError(t, os.WriteFile(oldPath, []byte(oldSnap), 0o644))
	require.NoError(t, os.WriteFile(newPath, []byte(newSnap), 0o644))
	code, out, errOut := runSD(t, "--baseline", oldPath, "--new", newPath, "--cap-warning-pct", "0")
	require.Equal(t, exitOK, code, errOut)
	assert.Contains(t, out, "| f | CPUInstructions | 1000 | 1000 | 0 | 0.00% |")
	assert.NotContains(t, out, "compared as new")
	assert.NotContains(t, errOut, "Warning: the baseline was measured on")
}

func TestDoctorArguments(t *testing.T) {
	ts := paddingRPC(t, 91406, 50000)
	defer ts.Close()
	dir := t.TempDir()
	tests := []struct {
		name       string
		args       []string
		stdin      string
		want       int
		wantStdout string
		wantStderr string
	}{
		{name: "--fixture without a value", args: []string{"doctor", "--fixture"}, want: exitError, wantStderr: "--fixture needs a value."},
		{name: "--rpc-url without a value", args: []string{"doctor", "--rpc-url"}, want: exitError, wantStderr: "--rpc-url needs a value."},
		{name: "unknown option", args: []string{"doctor", "--nope"}, want: exitError, wantStderr: "Unknown option --nope."},
		{name: "equals forms", args: []string{"doctor", "--rpc-url=" + ts.URL, "--fixture=" + filepath.Join(dir, "missing.json")}, want: exitError, wantStdout: "[FAIL] Fixture readable:"},
		{name: "fixture from standard input", args: []string{"doctor", "--rpc-url", ts.URL, "--fixture", "-"}, stdin: "{", want: exitError, wantStdout: "decode fixture JSON"},
		{name: "fixture entry without xdr", args: []string{"doctor", "--rpc-url", ts.URL, "--fixture", "-"}, stdin: `[{"name": "f", "xdr": ""}]`, want: exitError, wantStdout: "Fixture entry f: has no xdr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(context.Background(), tt.args, strings.NewReader(tt.stdin), &stdout, &stderr)
			assert.Equal(t, tt.want, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}

func TestDoctorUnreachableRPC(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	url := ts.URL
	ts.Close()
	code, out, _ := runSD(t, "doctor", "--rpc-url", url)
	assert.Equal(t, exitError, code)
	for _, want := range []string{"[FAIL] RPC reachable:", "[FAIL] Methods not served or unusable", "[FAIL] Network and protocol: could not be read", "[FAIL] Limits readable:"} {
		assert.Contains(t, out, want)
	}
}

func TestSwitchProviderSkipsUnusableFallbacks(t *testing.T) {
	notJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer notJSON.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	downURL := down.URL
	down.Close()
	good := paddingRPC(t, 1000, 50000)
	defer good.Close()

	var stderr bytes.Buffer
	got, rest, ok := switchProvider(context.Background(), []string{downURL, notJSON.URL, good.URL}, "Test SDF Network ; September 2015", &stderr)
	require.True(t, ok, stderr.String())
	assert.Equal(t, good.URL, got)
	assert.Empty(t, rest)
	assert.Contains(t, stderr.String(), "cannot be reached")
	assert.Contains(t, stderr.String(), "is not usable")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, ok = switchProvider(ctx, []string{good.URL}, "Test SDF Network ; September 2015", &stderr)
	assert.False(t, ok)
	_, _, ok = switchProvider(context.Background(), nil, "x", &stderr)
	assert.False(t, ok)
}

func TestNewRateLimiterAndContext(t *testing.T) {
	assert.Nil(t, newRateLimiter(0))
	assert.Nil(t, newRateLimiter(-1))
	ctx := context.Background()
	assert.Equal(t, ctx, withRateLimiter(ctx, nil))
	assert.Nil(t, rateLimiterFrom(ctx))
	var nilLimiter *rateLimiter
	assert.NoError(t, nilLimiter.wait(ctx))
}

func TestSnapshotNetworkMapsLocalPassphrase(t *testing.T) {
	assert.Equal(t, "local", snapshotNetwork(&Snapshot{Network: localNetworkPassphrase, GeneratedAt: "2026-12-01T00:00:00Z"}))
	assert.Equal(t, "testnet", snapshotNetwork(&Snapshot{Network: "testnet", GeneratedAt: "2026-12-01T00:00:00Z"}))
	assert.Equal(t, "", snapshotNetwork(&Snapshot{Network: localNetworkPassphrase}))
}

func TestMethodServedAndLedgerEntryExists(t *testing.T) {
	answer := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answer))
	}))
	defer ts.Close()
	key, err := accountLedgerKey("GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ")
	require.NoError(t, err)
	tests := []struct {
		name              string
		answer            string
		served, servedErr bool
		exists, existsErr bool
	}{
		{name: "method not found", answer: `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`, served: false, existsErr: true},
		{name: "other error means served", answer: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid params"}}`, served: true, existsErr: true},
		{name: "entry found", answer: `{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"AAAA"}]}}`, served: true, exists: true},
		{name: "no entry", answer: `{"jsonrpc":"2.0","id":1,"result":{"entries":[]}}`, served: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answer = tt.answer
			served, err := methodServed(context.Background(), ts.URL, "getLedgerEntries", map[string]any{"keys": []string{}})
			assert.Equal(t, tt.servedErr, err != nil, "methodServed error: %v", err)
			assert.Equal(t, tt.served, served)
			exists, err := ledgerEntryExists(context.Background(), ts.URL, key)
			assert.Equal(t, tt.existsErr, err != nil, "ledgerEntryExists error: %v", err)
			assert.Equal(t, tt.exists, exists)
		})
	}
	_, err = accountLedgerKey("not an account")
	assert.Error(t, err)
	_, err = contractInstanceKey("not a contract")
	assert.Error(t, err)
}
