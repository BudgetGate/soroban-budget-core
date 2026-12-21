package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRPCHeaders(t *testing.T) {
	t.Run("empty is no headers", func(t *testing.T) {
		h, err := parseRPCHeaders("   ")
		require.NoError(t, err)
		assert.Nil(t, h)
	})
	t.Run("semicolon pairs", func(t *testing.T) {
		h, err := parseRPCHeaders("Authorization: Bearer abc.def; X-API-Key: key123")
		require.NoError(t, err)
		assert.Equal(t, "Bearer abc.def", h.Get("Authorization"))
		assert.Equal(t, "key123", h.Get("X-API-Key"))
	})
	t.Run("newline pairs and colons in value", func(t *testing.T) {
		h, err := parseRPCHeaders("X-One: a:b:c\nX-Two:  two words  \n")
		require.NoError(t, err)
		assert.Equal(t, "a:b:c", h.Get("X-One"))
		assert.Equal(t, "two words", h.Get("X-Two"))
	})
	t.Run("same name keeps last value", func(t *testing.T) {
		h, err := parseRPCHeaders("X-Key: old; X-Key: new")
		require.NoError(t, err)
		assert.Equal(t, []string{"new"}, h.Values("X-Key"))
	})
	bad := []struct {
		name string
		raw  string
	}{
		{"no colon", "Authorization Bearer top-secret-value"},
		{"empty name", ": top-secret-value"},
		{"invalid name character", "Bad Name: top-secret-value"},
		{"invalid value control byte", "X-Key: top-secret\x01value"},
		{"only separators", ";;"},
	}
	for _, tt := range bad {
		t.Run("malformed "+tt.name, func(t *testing.T) {
			_, err := parseRPCHeaders(tt.raw)
			require.Error(t, err)
			assert.Contains(t, err.Error(), rpcHeadersEnv)
			assert.NotContains(t, err.Error(), "top-secret", "the value must not be echoed")
		})
	}
}

// showCapsRPC answers the requests --show-caps makes and records the headers it received.
func showCapsRPC(t *testing.T, record func(http.Header)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if record != nil {
			record(r.Header.Clone())
		}
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
}

func TestRPCHeadersSentAndNeverPrinted(t *testing.T) {
	const secret = "Bearer header-secret-token-123"
	const apiKey = "api-key-secret-456"
	t.Setenv(rpcHeadersEnv, "Authorization: "+secret+"; X-API-Key: "+apiKey)

	var seen http.Header
	srv := showCapsRPC(t, func(h http.Header) {
		if seen == nil {
			seen = h
		}
	})
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--show-caps", "--rpc-url", srv.URL}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, "stderr: %s", stderr.String())
	require.NotNil(t, seen)
	assert.Equal(t, secret, seen.Get("Authorization"))
	assert.Equal(t, apiKey, seen.Get("X-API-Key"))
	assert.Contains(t, stdout.String(), "CPUInstructions 400000000")
	assert.NotContains(t, stdout.String(), "header-secret-token-123")
	assert.NotContains(t, stderr.String(), "header-secret-token-123")
	assert.NotContains(t, stdout.String(), "api-key-secret-456")
	assert.NotContains(t, stderr.String(), "api-key-secret-456")
}

func TestRPCHeadersMalformedExits2WithoutEcho(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{"missing colon", "Authorization Bearer hidden-secret-xyz"},
		{"invalid name", "Bad Name: hidden-secret-xyz"},
		{"invalid value", "X-Key: hidden-secret-xyz\x01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(rpcHeadersEnv, tt.raw)
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer srv.Close()

			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"--show-caps", "--rpc-url", srv.URL}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Zero(t, calls.Load(), "a malformed header list must stop before any RPC call")
			assert.Contains(t, stderr.String(), rpcHeadersEnv)
			assert.NotContains(t, stderr.String(), "hidden-secret-xyz")
		})
	}
}

func TestRPCHeadersNotSentAfterCrossHostRedirect(t *testing.T) {
	const secret = "Bearer redirect-secret-token"
	const apiKey = "redirect-api-key"
	t.Setenv(rpcHeadersEnv, "Authorization: "+secret+"; X-API-Key: "+apiKey)

	var mu sync.Mutex
	var targetHeaders http.Header
	target := showCapsRPC(t, func(h http.Header) {
		mu.Lock()
		defer mu.Unlock()
		if targetHeaders == nil {
			targetHeaders = h
		}
	})
	defer target.Close()

	var originHeaders http.Header
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if originHeaders == nil {
			originHeaders = r.Header.Clone()
		}
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusPermanentRedirect)
	}))
	defer origin.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--show-caps", "--rpc-url", origin.URL}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, "stderr: %s", stderr.String())
	require.NotNil(t, originHeaders)
	assert.Equal(t, secret, originHeaders.Get("Authorization"))
	assert.Equal(t, apiKey, originHeaders.Get("X-API-Key"))
	require.NotNil(t, targetHeaders)
	assert.Empty(t, targetHeaders.Get("Authorization"), "Authorization must not cross a host redirect")
	assert.Empty(t, targetHeaders.Get("X-API-Key"), "custom headers must not cross a host redirect")
	assert.NotContains(t, stdout.String(), "redirect-secret-token")
	assert.NotContains(t, stderr.String(), "redirect-secret-token")
}

// TestRPCHeadersLeaveSharedClientUnchanged checks that the redirect rule for custom headers is
// set on a per-request copy: the run's client is shared by concurrent requests.
func TestRPCHeadersLeaveSharedClientUnchanged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer srv.Close()
	shared := &http.Client{Timeout: 5 * time.Second}
	ctx := withRPCConfig(context.Background(), rpcConfig{Client: shared})
	ctx = withRPCHeaders(ctx, http.Header{"X-Api-Key": []string{"k"}})
	_, err := postJSONRPC(ctx, srv.URL, "getNetwork", nil)
	require.NoError(t, err)
	assert.Nil(t, shared.CheckRedirect, "the shared client must not be changed")
}

func TestRPCHeadersSameHostRedirects(t *testing.T) {
	var got []string
	var hops atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("X-Api-Key"))
		if r.URL.Path == "/loop" {
			http.Redirect(w, r, "/loop", http.StatusTemporaryRedirect)
			return
		}
		if hops.Add(1) == 1 {
			http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer srv.Close()
	ctx := withRPCHeaders(context.Background(), http.Header{"X-Api-Key": []string{"k"}})
	_, err := postJSONRPC(ctx, srv.URL, "getNetwork", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"k", "k"}, got, "a redirect on the same host keeps the headers")

	_, err = postJSONRPC(ctx, srv.URL+"/loop", "getNetwork", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stopped after 10 redirects")
	assert.NotContains(t, err.Error(), "k\"")

	h, err := parseRPCHeaders("X-A: 1;; ;\nX-B: 2")
	require.NoError(t, err)
	assert.Equal(t, "1", h.Get("X-A"))
	assert.Equal(t, "2", h.Get("X-B"))
}
