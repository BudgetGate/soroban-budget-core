package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testRetryConfig(stderr io.Writer, retries int) rpcConfig {
	return rpcConfig{
		Client:    &http.Client{Timeout: 5 * time.Second},
		Retries:   retries,
		RetryBase: time.Millisecond,
		RetryMax:  10 * time.Millisecond,
		Stderr:    stderr,
	}
}

// TestPostJSONRPC_Retries covers which failures are retried, which are not, and what is printed.
func TestPostJSONRPC_Retries(t *testing.T) {
	tests := []struct {
		name      string
		retries   int
		handler   func(calls int, w http.ResponseWriter)
		wantCalls int
		wantErr   string
		wantLog   string
	}{
		{
			name:    "503 then 200 succeeds after one retry",
			retries: 1,
			handler: func(calls int, w http.ResponseWriter) {
				if calls == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte("busy"))
					return
				}
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			},
			wantCalls: 2,
			wantLog:   "RPC getNetwork failed (attempt 1 of 2)",
		},
		{
			name:    "429 with Retry-After is retried",
			retries: 1,
			handler: func(calls int, w http.ResponseWriter) {
				if calls == 1 {
					w.Header().Set("Retry-After", "5")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			},
			wantCalls: 2,
			wantLog:   "HTTP 429",
		},
		{
			name:    "400 is not retried",
			retries: 3,
			handler: func(calls int, w http.ResponseWriter) {
				w.WriteHeader(http.StatusBadRequest)
			},
			wantCalls: 1,
			wantErr:   "rpc returned HTTP 400",
		},
		{
			name:    "zero retries makes one attempt",
			retries: 0,
			handler: func(calls int, w http.ResponseWriter) {
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			wantCalls: 1,
			wantErr:   "rpc returned HTTP 503",
		},
		{
			name:    "retries exhausted returns the last error",
			retries: 2,
			handler: func(calls int, w http.ResponseWriter) {
				w.WriteHeader(http.StatusBadGateway)
			},
			wantCalls: 3,
			wantErr:   "rpc returned HTTP 502",
			wantLog:   "attempt 2 of 3",
		},
		{
			name:    "500 is not retried",
			retries: 3,
			handler: func(calls int, w http.ResponseWriter) {
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantCalls: 1,
			wantErr:   "rpc returned HTTP 500",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int64
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				tt.handler(int(calls.Load()), w)
			}))
			defer ts.Close()

			var stderr bytes.Buffer
			cfg := testRetryConfig(&stderr, tt.retries)
			body, err := postJSONRPC(withRPCConfig(context.Background(), cfg), ts.URL+"/SECRET?apikey=SECRET", "getNetwork", nil)
			assert.Equal(t, tt.wantCalls, int(calls.Load()))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, body)
			} else {
				require.NoError(t, err)
				assert.NotNil(t, body)
			}
			assert.Equal(t, tt.wantLog != "", stderr.Len() > 0, "stderr: %q", stderr.String())
			assert.Contains(t, stderr.String(), tt.wantLog)
			assert.NotContains(t, stderr.String(), "SECRET")
		})
	}
}

// A JSON-RPC error object, a simulation error and a decode error are answers, not transient
// failures: they are never retried.
func TestPostJSONRPC_AnswerErrorsAreNotRetried(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "JSON-RPC error", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad parameters"}}`, wantErr: "rpc returned error: -32602 bad parameters"},
		{name: "simulation error", body: `{"jsonrpc":"2.0","id":1,"result":{"error":"HostError: trap"}}`, wantErr: "simulation failed: HostError: trap"},
		{name: "decode error", body: `{"jsonrpc":"2.0","id":1,"result":{"minResourceFee":"100","latestLedger":5}}`, wantErr: "lacks result.transactionData"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int64
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer ts.Close()

			var stderr bytes.Buffer
			_, err := SimulateTransaction(withRPCConfig(context.Background(), testRetryConfig(&stderr, 3)), ts.URL, "AAAA")
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, int64(1), calls.Load(), "not retried")
			assert.Empty(t, stderr.String())
		})
	}
}

func TestPostJSONRPC_TransportErrorRetried(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := ts.URL
	ts.Close() // connection refused from now on

	var stderr bytes.Buffer
	cfg := testRetryConfig(&stderr, 2)
	_, err := postJSONRPC(withRPCConfig(context.Background(), cfg), url+"?key=SECRET", "getNetwork", nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "rpc post failed")
	assert.Contains(t, stderr.String(), "attempt 2 of 3")
	assert.NotContains(t, stderr.String(), "SECRET")
}

func TestPostJSONRPC_CancelDuringBackoffStops(t *testing.T) {
	var calls atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()

	cfg := testRetryConfig(io.Discard, 5)
	cfg.RetryBase = time.Second
	cfg.RetryMax = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := postJSONRPC(withRPCConfig(ctx, cfg), ts.URL, "getNetwork", nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, int64(1), calls.Load())
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestRetryDelay(t *testing.T) {
	cfg := rpcConfig{RetryBase: time.Second, RetryMax: 5 * time.Second}
	assert.Equal(t, time.Second, retryDelay(cfg, 0, nil))
	assert.Equal(t, 2*time.Second, retryDelay(cfg, 1, nil))
	assert.Equal(t, 4*time.Second, retryDelay(cfg, 2, nil))
	assert.Equal(t, 5*time.Second, retryDelay(cfg, 3, nil))
	assert.Equal(t, 5*time.Second, retryDelay(cfg, 100, nil))

	ra := &httpStatusError{Code: 429, RetryAfter: 2 * time.Second, HasRetryAfter: true}
	assert.Equal(t, 2*time.Second, retryDelay(cfg, 0, ra))
	ra.RetryAfter = 100 * time.Second
	assert.Equal(t, 5*time.Second, retryDelay(cfg, 0, ra), "Retry-After is capped")
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		value  string
		want   time.Duration
		wantOK bool
	}{
		{"", 0, false},
		{"0", 0, true},
		{"5", 5 * time.Second, true},
		{"-1", 0, false},
		{"bulk", 0, false},
		{now.Add(10 * time.Second).Format(http.TimeFormat), 10 * time.Second, true},
		{now.Add(-10 * time.Second).Format(http.TimeFormat), 0, true},
	}
	for _, tt := range tests {
		got, ok := parseRetryAfter(tt.value, now)
		assert.Equal(t, tt.wantOK, ok, tt.value)
		assert.Equal(t, tt.want, got, tt.value)
	}
}

// sendTransaction must never be retried: a 503 could mean the transaction was accepted.
func TestExecute_SendTransactionNotRetried(t *testing.T) {
	var calls atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if req.Method == "sendTransaction" {
			calls.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	e := Executor{
		RPCURL:       ts.URL,
		Timeout:      time.Second,
		PollInterval: time.Millisecond,
	}
	_, err := e.send(withRPCConfig(context.Background(), testRetryConfig(io.Discard, 3)), "signed", 0, 0, 0)
	require.Error(t, err)
	assert.ErrorContains(t, err, "rpc returned HTTP 503")
	assert.Equal(t, int64(1), calls.Load(), "sendTransaction is sent once")
}

// Through the CLI: --rpc-retries 3 still sends sendTransaction once, and the retry log never
// reaches stdout.
func TestRun_ExecuteSendNotRetried(t *testing.T) {
	kp := keypair.MustRandom()
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, kp)+`"}]`)
	t.Setenv(secretKeyEnv, kp.Seed())

	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"), sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
	inner := f.serve()
	defer inner.Close()

	var sends atomic.Int64
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var req struct {
			Method string `json:"method"`
		}
		assert.NoError(t, json.Unmarshal(raw, &req))
		if req.Method == "sendTransaction" {
			sends.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	defer outer.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", outer.URL, "--execute", "--rpc-retries", "3"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Equal(t, int64(1), sends.Load())
	assert.Contains(t, stderr.String(), "Failed to execute transfer: sendTransaction: rpc returned HTTP 503")
	assert.NotContains(t, stderr.String(), "RPC sendTransaction failed")
}

// One client per run: consecutive requests reuse the connection.
func TestPostJSONRPC_ReusesConnection(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.RemoteAddr] = true
		mu.Unlock()
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer ts.Close()

	cfg := rpcConfig{Client: &http.Client{Timeout: 5 * time.Second}}
	for i := 0; i < 3; i++ {
		_, err := postJSONRPC(withRPCConfig(context.Background(), cfg), ts.URL, "getNetwork", nil)
		require.NoError(t, err)
	}
	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, seen, 1, "requests arrive on the same connection")
}

// --rpc-timeout bounds a hanging request through run().
func TestRun_RPCTimeout(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "`+validFixtureXDR(t)+`"}]`)
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer ts.Close()
	defer close(release)

	start := time.Now()
	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--rpc-timeout", "50ms"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "Error reading network caps")
	assert.Less(t, time.Since(start), 2*time.Second)
}

// Numeric and option validation for the new flags.
func TestRun_NewFlagValidation(t *testing.T) {
	dir := t.TempDir()
	snap := writeFile(t, dir, "snap.json", `{"schema_version": "2.0", "functions": []}`)
	tests := []struct {
		args    []string
		wantErr string
	}{
		{[]string{"--rpc-retries", "-1"}, "--rpc-retries must not be negative."},
		{[]string{"--rpc-timeout", "0s"}, "--rpc-timeout must be above 0."},
		{[]string{"--rpc-timeout", "-1s"}, "--rpc-timeout must be above 0."},
		{[]string{"--sort", "bogus"}, "--sort must be fixture, severity or change."},
		{[]string{"--top", "-1"}, "--top must not be negative."},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.args), func(t *testing.T) {
			var stdout, stderr strings.Builder
			args := append([]string{"--baseline", snap, "--new", snap, "--cap-warning-pct", "0"}, tt.args...)
			code := run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tt.wantErr)
		})
	}
}
