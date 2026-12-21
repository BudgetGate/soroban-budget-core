package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const capturedHash = "af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb"

func TestTxRef(t *testing.T) {
	tests := []struct {
		name, network, explorer, hash, want string
	}{
		{"testnet", "testnet", "", capturedHash, "[`af658c97db23`](https://stellar.expert/explorer/testnet/tx/" + capturedHash + ")"},
		{"futurenet", "futurenet", "", capturedHash, "[`af658c97db23`](https://horizon-futurenet.stellar.org/transactions/" + capturedHash + ")"},
		{"mainnet", "mainnet", "", capturedHash, "[`af658c97db23`](https://stellar.expert/explorer/public/tx/" + capturedHash + ")"},
		{"local network has no explorer", "Standalone Network ; February 2017", "", capturedHash, "`af658c97db23`"},
		{"custom explorer wins", "local", "https://explorer.example/tx/", capturedHash, "[`af658c97db23`](https://explorer.example/tx/" + capturedHash + ")"},
		{"upper case hash is lowered in the link", "testnet", "", strings.ToUpper(capturedHash), "[`AF658C97DB23`](https://stellar.expert/explorer/testnet/tx/" + capturedHash + ")"},
		{"short hash gets no link", "testnet", "", "620d334be2d168f3", "`620d334be2d1`"},
		{"not hex gets no link", "testnet", "", strings.Repeat("g", 64), "`?`"},
		{"url characters get no link", "testnet", "", strings.Repeat("a", 60) + "/../", "`aaaaaaaaaaaa`"},
		{"empty", "testnet", "", "", "`?`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, txRef(tt.network, tt.explorer, tt.hash))
		})
	}
}

func TestParseExplorerURL(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "https://explorer.example/tx", want: "https://explorer.example/tx"},
		{in: "https://explorer.example/tx///", want: "https://explorer.example/tx"},
		{in: "http://explorer.example/tx", wantErr: true},
		{in: "javascript:alert(1)", wantErr: true},
		{in: "//explorer.example/tx", wantErr: true},
		{in: "https://", wantErr: true},
		{in: "https://user:pw@explorer.example/tx", wantErr: true},
		{in: "https://explorer.example/tx?x=1", wantErr: true},
		{in: "https://explorer.example/tx#frag", wantErr: true},
		{in: "https://explorer.example/a b", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseExplorerURL(tt.in)
			if tt.wantErr {
				assert.ErrorContains(t, err, "--explorer-url")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNextPollInterval(t *testing.T) {
	var got []time.Duration
	for cur := time.Second; len(got) < 7; cur = nextPollInterval(cur, time.Second) {
		got = append(got, cur)
	}
	assert.Equal(t, []time.Duration{time.Second, 1500 * time.Millisecond, 2250 * time.Millisecond, 3375 * time.Millisecond,
		5 * time.Second, 5 * time.Second, 5 * time.Second}, got)
}

// TestWaitOutcomes covers every way a wait ends without the call being applied.
func TestWaitOutcomes(t *testing.T) {
	notFound := capturedFile(t, "gettransaction_not_found.json") // latestLedgerCloseTime 1796188426
	closed := time.Unix(1796188426, 0)
	tests := []struct {
		name    string
		handler http.HandlerFunc
		expires time.Time
		timeout time.Duration
		want    error
		wantMsg string
	}{
		{name: "never found", timeout: 100 * time.Millisecond, want: errNotFoundYet, expires: closed.Add(time.Hour),
			handler: func(w http.ResponseWriter, r *http.Request) { w.Write(notFound) },
			wantMsg: "look it up with its hash or raise --execute-timeout"},
		{name: "expired for certain", timeout: 5 * time.Second, want: errExpired, expires: closed.Add(-time.Minute),
			handler: func(w http.ResponseWriter, r *http.Request) { w.Write(notFound) },
			wantMsg: "will never be applied"},
		{name: "rpc not answering", timeout: 100 * time.Millisecond, want: errRPCSilent, expires: closed.Add(time.Hour),
			handler: func(w http.ResponseWriter, r *http.Request) { http.Error(w, "bad gateway", http.StatusBadGateway) },
			wantMsg: "HTTP 502"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(tt.handler)
			defer ts.Close()
			e := Executor{RPCURL: ts.URL, PollInterval: time.Millisecond, Timeout: tt.timeout}
			_, err := e.wait(context.Background(), capturedHash, tt.expires)
			require.ErrorIs(t, err, tt.want)
			assert.Contains(t, err.Error(), capturedHash, "the message names the transaction")
			assert.Contains(t, err.Error(), tt.wantMsg)
		})
	}

	t.Run("interrupted", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(notFound) }))
		defer ts.Close()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		e := Executor{RPCURL: ts.URL, PollInterval: time.Millisecond, Timeout: time.Minute}
		_, err := e.wait(ctx, capturedHash, closed.Add(time.Hour))
		require.ErrorIs(t, err, context.Canceled)
		assert.Contains(t, err.Error(), capturedHash)
	})

	t.Run("a failed request does not end the wait", func(t *testing.T) {
		calls := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 1 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			w.Write(capturedFile(t, "gettransaction_success.json"))
		}))
		defer ts.Close()
		e := Executor{RPCURL: ts.URL, PollInterval: time.Millisecond, Timeout: 5 * time.Second}
		got, err := e.wait(context.Background(), capturedHash, time.Now().Add(time.Hour))
		require.NoError(t, err)
		assert.Equal(t, "SUCCESS", got.Status)
	})
}

// A transaction that is never found: the run exits 2, and the full hash of the submitted call is
// printed when it is accepted, in the error, and again in the summary of submitted calls.
func TestRunExecuteNeverFound(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	t.Setenv(secretKeyEnv, kp.Seed())
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, kp)+`"}]`)
	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
		sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_not_found.json"}}
	ts := f.serve()
	defer ts.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--rpc-url", ts.URL, "--fixture", fixture, "--execute", "--execute-timeout", "150ms"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "Submitted transfer: tx "+capturedHash)
	assert.Contains(t, stderr.String(), "transaction "+capturedHash+" was not found yet after 150ms")
	assert.Contains(t, stderr.String(), "  transfer: tx "+capturedHash)
}

func TestRunExecuteProgress(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	t.Setenv(secretKeyEnv, kp.Seed())
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "transfer", "fixture_id": "t", "xdr": "`+transferEnvelope(t, kp)+`"}]`)
	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
		sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_not_found.json", "gettransaction_success.json"}}
	ts := f.serve()
	defer ts.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--rpc-url", ts.URL, "--fixture", fixture, "--execute"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitOK, code, stderr.String())
	for _, want := range []string{
		"Executing transfer...",
		"Submitted transfer: tx " + capturedHash,
		"Waiting for confirmation: transfer (tx " + capturedHash + ")",
		"Result transfer: RAN in ",
	} {
		assert.Contains(t, stderr.String(), want)
	}
}

func TestRunExecuteOptions(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[]`)
	tests := []struct {
		name    string
		args    []string
		wantErr []string
	}{
		{"timeout without --execute", []string{"--execute-timeout", "10s"}, []string{"--execute-timeout only work with --execute"}},
		{"explorer without --execute", []string{"--explorer-url", "https://e.example"}, []string{"--explorer-url only work with --execute"}},
		{"both without --execute", []string{"--execute-timeout", "10s", "--explorer-url", "https://e.example"}, []string{"--execute-timeout and --explorer-url only work with --execute"}},
		{"timeout is zero", []string{"--execute", "--execute-timeout", "0s"}, []string{"--execute-timeout must be above 0 and at most 5m0s"}},
		{"timeout is longer than the transaction's validity", []string{"--execute", "--execute-timeout", "6m"}, []string{"at most 5m0s", "can never be applied"}},
		{"explorer is not https", []string{"--execute", "--explorer-url", "http://e.example"}, []string{"--explorer-url must be an https address"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(secretKeyEnv, keypair.MustRandom().Seed())
			var stdout, stderr strings.Builder
			args := append([]string{"--baseline", base, "--fixture", fixture, "--rpc-url", "http://127.0.0.1:9"}, tt.args...)
			assert.Equal(t, exitError, run(context.Background(), args, strings.NewReader(""), &stdout, &stderr))
			assert.Empty(t, stdout.String())
			for _, w := range tt.wantErr {
				assert.Contains(t, stderr.String(), w)
			}
		})
	}
}
