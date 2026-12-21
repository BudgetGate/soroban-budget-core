package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rpcMethods are the methods core calls. Each must go through the same envelope check.
var rpcMethods = []string{"simulateTransaction", "getLedgerEntries", "getNetwork", "getVersionInfo", "sendTransaction", "getTransaction"}

// fakeRPC answers every request with the same raw body. To cover the next method added to core,
// add its name to rpcMethods; no other change is needed.
func fakeRPC(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}

func TestCheckEnvelope(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string // empty: accepted
	}{
		{name: "result", body: `{"jsonrpc":"2.0","id":1,"result":{"a":1}}`},
		{name: "error", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"bad"}}`},
		{name: "error with null id", body: `{"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"parse error"}}`},
		{name: "surrounding whitespace", body: " \n" + `{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"},
		{name: "empty object", body: `{}`, wantErr: "jsonrpc version is missing"},
		{name: "no result and no error", body: `{"jsonrpc":"2.0","id":1}`, wantErr: "neither a result nor an error: {\"jsonrpc\":\"2.0\",\"id\":1}"},
		{name: "null result", body: `{"jsonrpc":"2.0","id":1,"result":null}`, wantErr: "neither a result nor an error"},
		{name: "answers another request", body: `{"jsonrpc":"2.0","id":7,"result":{}}`, wantErr: "has id 7, but the request had id 1"},
		{name: "string id", body: `{"jsonrpc":"2.0","id":"1","result":{}}`, wantErr: `has id "1"`},
		{name: "missing id with result", body: `{"jsonrpc":"2.0","result":{}}`, wantErr: "has id missing"},
		{name: "wrong jsonrpc version", body: `{"jsonrpc":"1.0","id":1,"result":{}}`, wantErr: `jsonrpc version is "1.0", expected "2.0"`},
		{name: "empty body", body: "", wantErr: "the response body is empty"},
		{name: "blank body", body: " \n\t", wantErr: "the response body is empty"},
		{name: "HTML page from a proxy", body: "<!DOCTYPE html>\n<html><body>Bad gateway</body></html>", wantErr: "an HTML page, not JSON"},
		{name: "cut off in the middle", body: `{"jsonrpc":"2.0","id":1,"result":{"entries":[{"xdr":"AAAA`, wantErr: "cut off in the middle"},
		{name: "plain text", body: "Unsupported path: /", wantErr: "not a JSON-RPC object"},
		{name: "JSON array", body: `[1,2]`, wantErr: "not a JSON-RPC object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkEnvelope([]byte(tt.body))
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// Every method gets the same check, and the message names the method and the host but never the
// URL's path or query, where providers put API keys.
func TestPostJSONRPC_Envelope(t *testing.T) {
	bodies := map[string]string{
		"empty object":   `{}`,
		"HTML":           "<html>Bad gateway</html>",
		"empty":          "",
		"cut off":        `{"jsonrpc":"2.0","id":1,"result":{"x":"`,
		"wrong version":  `{"jsonrpc":"1.0","id":1,"result":{}}`,
		"other request":  `{"jsonrpc":"2.0","id":2,"result":{}}`,
		"no result":      `{"jsonrpc":"2.0","id":1}`,
		"long garbage":   strings.Repeat("x", 5000),
		"unterminated 2": `{"jsonrpc":"2.0","id":1,"result":`,
	}
	for _, method := range rpcMethods {
		for name, body := range bodies {
			t.Run(method+"/"+name, func(t *testing.T) {
				ts := fakeRPC(t, http.StatusOK, body)
				defer ts.Close()
				secretURL := ts.URL + "/v1/SECRETKEY123?apikey=SECRETQUERY"

				got, err := postJSONRPC(context.Background(), secretURL, method, nil)
				require.Error(t, err)
				assert.Nil(t, got)
				msg := err.Error()
				assert.True(t, strings.HasPrefix(msg, method+": "), msg)
				assert.Contains(t, msg, strings.TrimPrefix(ts.URL, "http://"))
				assert.NotContains(t, msg, "SECRETKEY123")
				assert.NotContains(t, msg, "SECRETQUERY")
				assert.Less(t, len(msg), 400, "what the server sent is shortened")
			})
		}
	}
}

// Real captured responses still pass the check.
func TestCheckEnvelope_CapturedResponses(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	require.NoError(t, err)
	checked := 0
	for _, f := range files {
		name := filepath.Base(f)
		if !strings.HasPrefix(name, "simulate_") && !strings.HasPrefix(name, "getledgerentries_") && !strings.HasPrefix(name, "getnetwork") &&
			!strings.HasPrefix(name, "gettransaction_") && !strings.HasPrefix(name, "sendtransaction_") && !strings.HasPrefix(name, "getversioninfo_") {
			continue
		}
		b, err := os.ReadFile(f)
		require.NoError(t, err)
		t.Run(name, func(t *testing.T) { assert.NoError(t, checkEnvelope(b)) })
		checked++
	}
	assert.GreaterOrEqual(t, checked, 12)
}

// The case from the issue: a gateway that answers {} used to surface as "simulation returned no
// transactionData". Now the run says what the server sent.
func TestSimulateTransaction_EmptyObject(t *testing.T) {
	ts := fakeRPC(t, http.StatusOK, `{}`)
	defer ts.Close()
	_, err := SimulateTransaction(context.Background(), ts.URL, "AAAA")
	assert.ErrorContains(t, err, "simulateTransaction: unusable response from 127.0.0.1:")
	assert.ErrorContains(t, err, `jsonrpc version is missing, expected "2.0": {}`)
	assert.NotContains(t, err.Error(), "no transactionData")
}

// A result that lacks a field core needs is an error, never a zero.
func TestSimulateTransaction_MissingFields(t *testing.T) {
	txData := capturedTxData(t, "balance_check")
	tests := []struct {
		name    string
		result  string
		wantErr string
	}{
		{"complete", `{"transactionData":"` + txData + `","minResourceFee":"100","latestLedger":5}`, ""},
		{"no result fields", `{}`, "lacks result.transactionData, result.minResourceFee, result.latestLedger"},
		{"no transactionData", `{"minResourceFee":"100","latestLedger":5}`, "lacks result.transactionData:"},
		{"no minResourceFee", `{"transactionData":"` + txData + `","latestLedger":5}`, "lacks result.minResourceFee:"},
		{"no latestLedger", `{"transactionData":"` + txData + `","minResourceFee":"100"}`, "lacks result.latestLedger:"},
		{"zero latestLedger", `{"transactionData":"` + txData + `","minResourceFee":"100","latestLedger":0}`, "lacks result.latestLedger:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := fakeRPC(t, http.StatusOK, `{"jsonrpc":"2.0","id":1,"result":`+tt.result+`}`)
			defer ts.Close()
			_, err := SimulateTransaction(context.Background(), ts.URL, "AAAA")
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// Every failure of the envelope exits 2 and prints nothing on stdout.
func TestRun_BadEnvelopeExits2(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "`+validFixtureXDR(t)+`"}]`)
	for name, body := range map[string]string{
		"empty object": `{}`, "HTML": "<html></html>", "empty": "", "cut off": `{"jsonrpc":"2.0","id":1,"resu`,
		"wrong version": `{"jsonrpc":"1.0","id":1,"result":{}}`, "other request": `{"jsonrpc":"2.0","id":9,"result":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			ts := fakeRPC(t, http.StatusOK, body)
			defer ts.Close()
			var stdout, stderr strings.Builder
			code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), "getLedgerEntries: unusable response from")
		})
	}
}
