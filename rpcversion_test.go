package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The getVersionInfo files were captured on 2026-12-17 with
// {"jsonrpc":"2.0","id":1,"method":"getVersionInfo"}. The three JSON providers returned the same
// build; nodies.app does not serve the method at its root path and answers with plain text.
func TestParseVersionInfo_Captured(t *testing.T) {
	const build = "30.0.1-6b6ec60c8bde5a93984b6290065d3882d384b25d"
	tests := []struct {
		file   string
		want   RPCVersion
		wantOK bool
	}{
		{"getversioninfo_testnet.json", RPCVersion{Version: build, ProtocolVersion: 30}, true},
		{"getversioninfo_ankr-testnet.json", RPCVersion{Version: build, ProtocolVersion: 30}, true},
		{"getversioninfo_gatewayfm-mainnet.json", RPCVersion{Version: build, ProtocolVersion: 30}, true},
		{"getversioninfo_nodies.txt", RPCVersion{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			got, ok := parseVersionInfo(capturedFile(t, tt.file))
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseVersionInfo_Differences(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		want   RPCVersion
		wantOK bool
	}{
		{"older field name", `{"jsonrpc":"2.0","id":1,"result":{"version":"21.4.0","protocol_version":21}}`, RPCVersion{"21.4.0", 21}, true},
		{"no protocol", `{"jsonrpc":"2.0","id":1,"result":{"version":"22.0.0"}}`, RPCVersion{"22.0.0", 0}, true},
		{"negative protocol", `{"jsonrpc":"2.0","id":1,"result":{"version":"22.0.0","protocolVersion":-3}}`, RPCVersion{"22.0.0", 0}, true},
		{"no version", `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":30}}`, RPCVersion{}, false},
		{"method not found", `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`, RPCVersion{}, false},
		{"only control characters", `{"jsonrpc":"2.0","id":1,"result":{"version":"\u001b[31m\n"}}`, RPCVersion{"31m", 0}, true},
		{"not JSON", `<html>`, RPCVersion{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseVersionInfo([]byte(tt.body))
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCleanVersion(t *testing.T) {
	assert.Equal(t, "30.0.1-abc_def+x~1", cleanVersion("30.0.1-abc_def+x~1"))
	assert.Equal(t, "scriptx", cleanVersion("<script>|`[x]"))
	assert.Equal(t, "ab", cleanVersion("a\x1b\r\n|b"))
	long := cleanVersion(strings.Repeat("9", 500))
	assert.Len(t, long, maxVersionRunes)
}

func TestFetchRPCVersion(t *testing.T) {
	t.Run("server that reports it", func(t *testing.T) {
		ts := fakeRPC(t, http.StatusOK, string(capturedFile(t, "getversioninfo_testnet.json")))
		defer ts.Close()
		v, ok := FetchRPCVersion(context.Background(), ts.URL)
		require.True(t, ok)
		assert.Equal(t, "RPC server version 30.0.1-6b6ec60c8bde5a93984b6290065d3882d384b25d.", v.Line())
	})
	t.Run("server without the method is not an error", func(t *testing.T) {
		ts := fakeRPC(t, http.StatusNotFound, "Unsupported path: /")
		defer ts.Close()
		v, ok := FetchRPCVersion(context.Background(), ts.URL)
		assert.False(t, ok)
		assert.Empty(t, v.Line())
	})
	t.Run("its own time limit", func(t *testing.T) {
		release := make(chan struct{})
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
		defer ts.Close()
		defer close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, ok := FetchRPCVersion(ctx, ts.URL)
		assert.False(t, ok)
		assert.Less(t, time.Since(start), 2*time.Second)
	})
}

func TestProtocolNote(t *testing.T) {
	v := RPCVersion{Version: "30.0.1", ProtocolVersion: 30}
	assert.Empty(t, v.ProtocolNote(30))
	assert.Empty(t, v.ProtocolNote(0))
	assert.Empty(t, RPCVersion{Version: "1"}.ProtocolNote(30))
	assert.Equal(t, "The RPC server software is built for protocol 30, but the network limits above are from protocol 29.", v.ProtocolNote(29))
}

// versionRPC answers getVersionInfo with body, and everything else like paddingRPC.
func versionRPC(t *testing.T, versionBody string) *httptest.Server {
	pad := paddingRPC(t, 91406, 50000)
	t.Cleanup(pad.Close)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		if strings.Contains(string(raw), "getVersionInfo") {
			_, _ = w.Write([]byte(versionBody))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		pad.Config.Handler.ServeHTTP(w, r)
	}))
}

func TestRunFooterNamesRPCVersion(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "f", "fixture_id": "t", "xdr": "`+validFixtureXDR(t)+`"}]`)

	t.Run("reported, with a protocol mismatch", func(t *testing.T) {
		// getnetwork.json was captured at protocol 29; the captured version info says 30.
		ts := versionRPC(t, string(capturedFile(t, "getversioninfo_testnet.json")))
		defer ts.Close()
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Contains(t, stdout.String(), "RPC server version 30.0.1-6b6ec60c8bde5a93984b6290065d3882d384b25d.\n")
		assert.Contains(t, stdout.String(), "built for protocol 30, but the network limits above are from protocol 29.")
	})
	t.Run("not reported", func(t *testing.T) {
		ts := versionRPC(t, "Unsupported path: /")
		defer ts.Close()
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.NotContains(t, stdout.String(), "RPC server version")
	})
	t.Run("also shown when the run fails", func(t *testing.T) {
		// The caps lookup fails after the version was read, so the version still reaches stderr.
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			if strings.Contains(string(raw), "getVersionInfo") {
				_, _ = w.Write(capturedFile(t, "getversioninfo_testnet.json"))
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer ts.Close()
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "RPC server version 30.0.1-")
	})
}
