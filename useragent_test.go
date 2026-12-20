package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultUserAgent(t *testing.T) {
	ua := defaultUserAgent()
	assert.True(t, strings.HasPrefix(ua, "soroban-budget-core/"), ua)
	assert.Contains(t, ua, "(+"+projectURL+")")
	assert.NotContains(t, ua, "\n")
}

// Every RPC method core calls goes through the same request builder and sends the same header.
func TestPostJSONRPC_UserAgent(t *testing.T) {
	for _, method := range rpcMethods {
		t.Run(method, func(t *testing.T) {
			var got string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("User-Agent")
				w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
			}))
			defer ts.Close()
			_, err := postJSONRPC(context.Background(), ts.URL, method, nil)
			require.NoError(t, err)
			assert.Equal(t, defaultUserAgent(), got)
		})
	}
}

func TestRunUserAgentSuffix(t *testing.T) {
	dir := t.TempDir()
	snap := filepath.Join(dir, "snap.json")
	require.NoError(t, os.WriteFile(snap, []byte(`{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`), 0o644))

	var mu sync.Mutex
	var seen []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("User-Agent"))
		mu.Unlock()
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer ts.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", snap, "--new", snap, "--rpc-url", ts.URL, "--user-agent-suffix", "acme-org"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	require.NotEmpty(t, seen)
	for _, ua := range seen {
		assert.Equal(t, defaultUserAgent()+" acme-org", ua)
	}

	tests := []struct {
		name    string
		suffix  string
		wantErr string
	}{
		{"empty ok without flag", "", ""},
		{"space", "acme org", "--user-agent-suffix must be"},
		{"newline", "acme\nX-Injected: yes", "--user-agent-suffix must be"},
		{"too long", strings.Repeat("a", 33), "--user-agent-suffix must be"},
		{"starts with dash", "-acme", "--user-agent-suffix must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.wantErr == "" {
				return
			}
			var out, errOut bytes.Buffer
			args := []string{"--baseline", snap, "--new", snap, "--rpc-url", ts.URL}
			if tt.suffix != "" {
				args = append(args, "--user-agent-suffix", tt.suffix)
			}
			code := run(context.Background(), args, strings.NewReader(""), &out, &errOut)
			assert.Equal(t, exitError, code)
			assert.Empty(t, out.String())
			assert.Contains(t, errOut.String(), tt.wantErr)
		})
	}
}

// --execute sends the same User-Agent on every request it makes (sequence lookup, simulation,
// submission and result polling).
func TestExecuteUserAgentSuffix(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	base := writeFile(t, dir, "base.json", `{"schema_version":"2.0","functions":[]}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name":"transfer","fixture_id":"t","xdr":"`+transferEnvelope(t, kp)+`"}]`)
	t.Setenv(secretKeyEnv, kp.Seed())

	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
		sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"},
		wantUA: defaultUserAgent() + " acme-org"}
	ts := f.serve()
	defer ts.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--execute", "--user-agent-suffix", "acme-org"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitOK, code, stderr.String())
	assert.Contains(t, stdout.String(), "✅ RAN")
}
