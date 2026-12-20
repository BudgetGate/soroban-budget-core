package main

import (
	"io"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// capturedResponse returns a simulateTransaction response captured from soroban-testnet
// (see testdata/README.md).
func capturedResponse(t *testing.T, fixture string) []byte {
	t.Helper()
	return capturedFile(t, "simulate_"+fixture+".json")
}

// capturedFile returns a file from testdata/.
func capturedFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return b
}

// capturedTxData returns the transactionData of a captured simulateTransaction response.
func capturedTxData(t *testing.T, fixture string) string {
	t.Helper()
	var resp SimulateTransactionResponse
	require.NoError(t, json.Unmarshal(capturedResponse(t, fixture), &resp))
	require.NotEmpty(t, resp.Result.TransactionData)
	return resp.Result.TransactionData
}

func TestSimulateTransaction(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    func(t *testing.T) []byte
		wantErr string
		check   func(t *testing.T, resp *SimulateTransactionResponse)
	}{
		{
			name:   "captured balance_check response",
			status: http.StatusOK,
			body:   func(t *testing.T) []byte { return capturedResponse(t, "balance_check") },
			check: func(t *testing.T, resp *SimulateTransactionResponse) {
				assert.Equal(t, capturedTxData(t, "balance_check"), resp.Result.TransactionData)
				assert.Nil(t, resp.Result.Cost) // current RPCs omit the legacy cost field
			},
		},
		{
			name:   "captured transfer_to_contract response",
			status: http.StatusOK,
			body:   func(t *testing.T) []byte { return capturedResponse(t, "transfer_to_contract") },
			check: func(t *testing.T, resp *SimulateTransactionResponse) {
				assert.Equal(t, capturedTxData(t, "transfer_to_contract"), resp.Result.TransactionData)
			},
		},
		{
			// Older RPCs also returned a cost field. Current testnet does not, so this body is
			// hand-written around a captured transactionData.
			name:   "legacy cost field",
			status: http.StatusOK,
			body: func(t *testing.T) []byte {
				return []byte(`{"jsonrpc":"2.0","id":1,"result":{"transactionData":"` + capturedTxData(t, "balance_check") + `","minResourceFee":"100","latestLedger":5,"cost":{"cpuInsns":"150000","memBytes":"2048"}}}`)
			},
			check: func(t *testing.T, resp *SimulateTransactionResponse) {
				require.NotNil(t, resp.Result.Cost)
				assert.Equal(t, "2048", resp.Result.Cost.MemoryBytes)
			},
		},
		{
			// A failed simulation is reported in result.error, not as a JSON-RPC error.
			name:   "simulation error",
			status: http.StatusOK,
			body: func(t *testing.T) []byte {
				return []byte(`{"jsonrpc":"2.0","id":1,"result":{"error":"HostError: Error(WasmVm, InvalidAction)"}}`)
			},
			wantErr: "HostError",
		},
		{
			name:   "JSON-RPC error",
			status: http.StatusOK,
			body: func(t *testing.T) []byte {
				return []byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"invalid parameters"}}`)
			},
			wantErr: "rpc returned error: -32602 invalid parameters",
		},
		{
			name:    "HTTP 500 with empty body",
			status:  http.StatusInternalServerError,
			body:    func(t *testing.T) []byte { return nil },
			wantErr: "rpc returned HTTP 500: (empty body)",
		},
		{
			// What a proxy or rate limiter in front of the RPC typically sends.
			name:    "HTTP 403 HTML page",
			status:  http.StatusForbidden,
			body:    func(t *testing.T) []byte { return []byte("<html>\n  <body>Access denied</body>\n</html>") },
			wantErr: "rpc returned HTTP 403: <html> <body>Access denied</body> </html>",
		},
		{
			// A valid-looking result must not be trusted when the status says the request failed.
			name:    "HTTP 502 with result body",
			status:  http.StatusBadGateway,
			body:    func(t *testing.T) []byte { return capturedResponse(t, "balance_check") },
			wantErr: "rpc returned HTTP 502",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tt.body(t)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
				w.WriteHeader(tt.status)
				w.Write(body)
			}))
			defer ts.Close()

			resp, err := SimulateTransaction(context.Background(), ts.URL, "AAAAAAA...")
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, resp)
				return
			}
			require.NoError(t, err)
			tt.check(t, resp)
		})
	}
}

func TestSimulateTransaction_ContextDeadline(t *testing.T) {
	// A hung RPC must not block the CLI: the request fails when the context expires.
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer ts.Close()
	defer close(release) // runs before ts.Close, which waits for the handler to return

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	resp, err := SimulateTransaction(ctx, ts.URL, "AAAAAAA...")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Nil(t, resp)
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestPostJSONRPC_ResponseSize(t *testing.T) {
	tests := []struct {
		name    string
		size    int64
		wantErr string
	}{
		{name: "at the limit", size: maxResponseBytes},
		{name: "over the limit", size: maxResponseBytes + 1, wantErr: "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// A valid response padded with whitespace to the size under test.
				const envelope = `{"jsonrpc":"2.0","id":1,"result":{}}`
				w.Write([]byte(envelope))
				w.Write(bytes.Repeat([]byte(" "), int(tt.size)-len(envelope)))
			}))
			defer ts.Close()

			body, err := postJSONRPC(context.Background(), ts.URL, "getNetwork", nil)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, body)
				return
			}
			require.NoError(t, err)
			assert.Len(t, body, int(tt.size))
		})
	}
}

func TestParseTransactionData(t *testing.T) {
	tests := []struct {
		name    string
		input   func(t *testing.T) string
		want    Resources
		wantErr bool
	}{
		{
			// Instructions include the RPC's 50,000 pad: this is the declared value.
			// Footprint: native contract instance + source account.
			name:  "captured balance_check",
			input: func(t *testing.T) string { return capturedTxData(t, "balance_check") },
			want:  Resources{CPUInstructions: 141406, ReadBytes: 144, WriteBytes: 0, ReadEntries: 2, WriteEntries: 0},
		},
		{
			// The transfer also reads a 216-byte contract-data balance entry, yet ReadBytes is the
			// same as balance_check's: live contract storage is not charged as disk reads.
			// Writes: source account + contract balance entry.
			name:  "captured transfer_to_contract",
			input: func(t *testing.T) string { return capturedTxData(t, "transfer_to_contract") },
			want:  Resources{CPUInstructions: 268663, ReadBytes: 144, WriteBytes: 368, ReadEntries: 3, WriteEntries: 2},
		},
		{
			// Counter contract after its instance and code were archived, simulated with a
			// leeway of 1,000,000: the figures include restoring both entries.
			name:  "captured archived counter",
			input: func(t *testing.T) string { return capturedTxData(t, "archived_counter") },
			want:  Resources{CPUInstructions: 1474777, ReadBytes: 708, WriteBytes: 788, ReadEntries: 3, WriteEntries: 3, ArchivedEntries: 2},
		},
		{name: "empty", input: func(t *testing.T) string { return "" }, wantErr: true},
		{name: "not XDR", input: func(t *testing.T) string { return "not-xdr" }, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseTransactionData(tt.input(t))
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			got := res
			got.Footprint = Footprint{} // covered by TestParseTransactionData_Footprints
			assert.Equal(t, tt.want, got)
			assert.Equal(t, int(tt.want.ReadEntries), len(res.Footprint.ReadOnly)+len(res.Footprint.ReadWrite))
			assert.Equal(t, int(tt.want.WriteEntries), len(res.Footprint.ReadWrite))
		})
	}
}

// paddingRPC mimics soroban-testnet: declared instructions are actual + max(leeway, minPad).
// It answers getLedgerEntries and getNetwork with the captured testnet responses, so a CLI run
// against it can read network caps.

// fixtureRPC serves caps and a fixed measurement for each fixture transaction XDR. Delays are
// keyed by the transaction XDR, so a test can force entries to finish in a chosen order. When
// completions is not nil, the first completion of each transaction XDR is appended to it.
func fixtureRPC(t *testing.T, actual, minPad int64, delays map[string]time.Duration, completions *completionLog) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Transaction    string `json:"transaction"`
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))

		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
			return
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
			return
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
			return
		case "simulateTransaction":
		default:
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		tx := req.Params.Transaction
		if d := delays[tx]; d > 0 {
			time.Sleep(d)
		}
		if completions != nil && !strings.HasPrefix(tx, "AAAA") {
			completions.add(tx)
		}
		pad := max(req.Params.ResourceConfig.InstructionLeeway, minPad)
		txData := xdr.SorobanTransactionData{
			Resources: xdr.SorobanResources{
				Instructions:  xdr.Uint32(actual + pad),
				DiskReadBytes: 144,
				WriteBytes:    52,
			},
		}
		b64, err := xdr.MarshalBase64(txData)
		assert.NoError(t, err)
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"transactionData":"` + b64 + `","minResourceFee":"1000","latestLedger":1}}`))
	}))
}

// completionLog records the first completion of each fixture transaction XDR, in order.
type completionLog struct {
	mu    sync.Mutex
	seen  map[string]bool
	order []string
}

func (c *completionLog) add(tx string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	if c.seen[tx] {
		return
	}
	c.seen[tx] = true
	c.order = append(c.order, tx)
}

func (c *completionLog) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.order...)
}

func (c *completionLog) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = nil
	c.order = nil
}

func paddingRPC(t *testing.T, actual, minPad int64) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			return
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
			return
		}

		pad := max(req.Params.ResourceConfig.InstructionLeeway, minPad)
		txData := xdr.SorobanTransactionData{
			Resources: xdr.SorobanResources{
				Instructions:  xdr.Uint32(actual + pad),
				DiskReadBytes: 144,
				WriteBytes:    52,
			},
		}
		b64, err := xdr.MarshalBase64(txData)
		assert.NoError(t, err)
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"transactionData":"` + b64 + `","minResourceFee":"1000","latestLedger":1}}`))
	}))
}

func TestMeasureResources(t *testing.T) {
	tests := []struct {
		name    string
		minPad  int64
		wantErr string
	}{
		// Pad observed on soroban-testnet for the balance_check fixture.
		{name: "removes the provider pad", minPad: 50000},
		// A pad above the first pair's low leeway escalates to the next pair.
		{name: "escalates past a 1.2M pad", minPad: 1_200_000},
		{name: "escalates past a 2.5M pad", minPad: 2_500_000},
		// A provider whose minimum pad exceeds every pair must not yield a silently wrong figure.
		{name: "pad larger than every pair", minPad: 4_500_000, wantErr: "cannot measure exact CPU instructions: no leeway pair differed by 1000000"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := paddingRPC(t, 91406, tt.minPad)
			defer ts.Close()

			res, resp, err := MeasureResources(context.Background(), ts.URL, "AAAAAAA...")
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, resp)
			assert.Equal(t, int64(91406), res.CPUInstructions)
			assert.Equal(t, int64(144), res.ReadBytes)
			assert.Equal(t, int64(52), res.WriteBytes)
		})
	}
}

// archivedRPC answers every simulation with the captured response for an archived contract, and
// the config calls with the captured testnet responses, so a CLI run against it can read caps.
func archivedRPC(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))

		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		default:
			w.Write(capturedResponse(t, "archived_counter"))
		}
	}))
}

func TestMeasureResources_ArchivedEntries(t *testing.T) {
	ts := archivedRPC(t)
	defer ts.Close()

	_, _, err := MeasureResources(context.Background(), ts.URL, "AAAAAAA...")
	assert.ErrorContains(t, err, "archived ledger entries (2)")
}

func TestParseOptionalInt(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    *int64
		wantErr bool
	}{
		{name: "empty is unknown", input: "", want: nil},
		{name: "number", input: "2048", want: int64Ptr(2048)},
		{name: "not a number", input: "abc", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := parseOptionalInt(tt.input)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, v)
		})
	}
}

// URLs can carry API keys in the userinfo, path or query; only the scheme and host are shown.
func TestVerboseRPCLogging(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"latestLedger":100}}`))
	}))
	defer s.Close()

	var buf bytes.Buffer
	setRPCVerboseWriter(&buf)
	defer setRPCVerboseWriter(io.Discard)

	_, err := postJSONRPC(context.Background(), s.URL, "simulateTransaction", map[string]any{"transaction": "AAAA"})
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "RPC simulateTransaction duration=")
	assert.Contains(t, buf.String(), "ledger=100")
}

func TestRedactURL(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://soroban-testnet.stellar.org", "https://soroban-testnet.stellar.org"},
		{"https://rpc.example/SECRET-TOKEN/", "https://rpc.example"},
		{"https://rpc.example/?apikey=SECRET-TOKEN", "https://rpc.example"},
		{"https://user:SECRET-TOKEN@rpc.example:8443/x", "https://rpc.example:8443"},
		{"https://rpc.example/x#SECRET-TOKEN", "https://rpc.example"},
		{"not a url SECRET-TOKEN", "[invalid URL]"},
		{"", "[invalid URL]"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			assert.Equal(t, tt.want, redactURL(tt.in))
		})
	}
}

func TestPostJSONRPC_ErrorHidesURL(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	addr := ts.URL
	ts.Close() // connections to it now fail, and the error would name the URL

	_, err := postJSONRPC(context.Background(), addr+"/SECRET-TOKEN?apikey=SECRET-TOKEN", "getNetwork", nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "SECRET-TOKEN")
	assert.Contains(t, err.Error(), addr)
}

func TestBodySnippet(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "empty", body: "", want: "(empty body)"},
		{name: "whitespace only", body: " \n\t ", want: "(empty body)"},
		{name: "collapses whitespace", body: "<html>\n  <body>Denied</body>\n</html>\n", want: "<html> <body>Denied</body> </html>"},
		{name: "exactly 200", body: strings.Repeat("a", 200), want: strings.Repeat("a", 200)},
		{name: "truncated at 200", body: strings.Repeat("a", 250), want: strings.Repeat("a", 200) + "…"},
		{name: "truncates by rune", body: strings.Repeat("é", 250), want: strings.Repeat("é", 200) + "…"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, bodySnippet([]byte(tt.body)))
		})
	}
}

// ledgerRPC answers simulations in order from pairs of (latestLedger, actual instructions); the
// declared instructions are actual + leeway, as with a pad smaller than the leeway. The last pair
// repeats.
func ledgerRPC(t *testing.T, sims [][2]int64) (*httptest.Server, *int) {
	calls := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params struct {
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		s := sims[min(calls, len(sims)-1)]
		calls++
		txData, err := xdr.MarshalBase64(xdr.SorobanTransactionData{Resources: xdr.SorobanResources{
			Instructions: xdr.Uint32(s[1] + req.Params.ResourceConfig.InstructionLeeway),
		}})
		assert.NoError(t, err)
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":%d}}`, txData, s[0])
	})), &calls
}

func TestMeasureResources_LedgerChange(t *testing.T) {
	tests := []struct {
		name      string
		sims      [][2]int64
		want      int64
		wantCalls int
		wantErr   string
	}{
		// Seen on testnet (OpenZeppelin fungible-votes delegate, 2026-12-02): 2,313,299 at one
		// ledger and 2,312,999 at the next, so the pair differed by 999,700 instead of 1,000,000.
		{name: "retries when a ledger closed between the simulations", sims: [][2]int64{{100, 2313299}, {101, 2312999}, {101, 2312999}, {101, 2312999}}, want: 2312999, wantCalls: 4},
		{name: "gives up after every attempt changed ledger", sims: [][2]int64{{100, 1}, {101, 2}, {101, 1}, {102, 2}, {102, 1}, {103, 2}}, wantCalls: 6, wantErr: "a ledger closed between the two simulations in each of 3 attempts"},
		// A mismatch on one ledger escalates to the next pair instead of retrying the same pair.
		{name: "a mismatch on one ledger escalates", sims: [][2]int64{{100, 2313299}, {100, 2312999}}, want: 2312999, wantCalls: 4},
		{name: "names every pair when each mismatches on one ledger", sims: [][2]int64{{100, 0}, {100, 1000}, {100, 0}, {100, 1000}, {100, 0}, {100, 1000}}, wantCalls: 6, wantErr: "cannot measure exact CPU instructions: no leeway pair differed by 1000000; tried (1000000,2000000): declared 1000000 and 2001000; (2000000,3000000): declared 2000000 and 3001000; (3000000,4000000): declared 3000000 and 4001000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, calls := ledgerRPC(t, tt.sims)
			defer ts.Close()

			res, _, err := MeasureResources(context.Background(), ts.URL, "AAAAAAA...")
			assert.Equal(t, tt.wantCalls, *calls)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, res.CPUInstructions)
		})
	}
}

func FuzzParseTransactionData(f *testing.F) {
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ParseTransactionData(s)
	})
}
