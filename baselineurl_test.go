package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadBaselineFromURL(t *testing.T) {
	const snapshot = `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-12-21T00:00:00Z", "functions": [{"name": "f", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}]}`
	mux := http.NewServeMux()
	mux.HandleFunc("/ok.json", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(snapshot)) })
	mux.HandleFunc("/missing.json", http.NotFound)
	mux.HandleFunc("/bad.json", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{bad`)) })
	mux.HandleFunc("/huge.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte(" "), maxInputBytes+1))
	})
	mux.HandleFunc("/to-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.invalid/ok.json", http.StatusFound)
	})
	mux.HandleFunc("/to-ok", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ok.json", http.StatusFound) })
	mux.HandleFunc("/slow.json", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 500 * time.Millisecond
	ctx := withRPCConfig(context.Background(), rpcConfig{Client: client})
	// A token in the query and a secret path, which must never be printed.
	secret := "?token=hunter2"

	tests := []struct {
		path      string
		wantErr   string
		wantFuncs int
	}{
		{path: "/ok.json", wantFuncs: 1},
		{path: "/to-ok", wantFuncs: 1},
		{path: "/missing.json", wantErr: "HTTP 404"},
		{path: "/bad.json", wantErr: "Error downloading baseline from " + srv.URL + ": "},
		{path: "/huge.json", wantErr: "larger than 16 MiB"},
		{path: "/to-http", wantErr: "redirected to a URL that is not https"},
		{path: "/slow.json", wantErr: "Client.Timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			var stderr bytes.Buffer
			s, code := readBaseline(ctx, srv.URL+tt.path+secret, strings.NewReader(""), &stderr)
			if tt.wantErr == "" {
				require.Equal(t, exitOK, code, stderr.String())
				assert.Len(t, s.Functions, tt.wantFuncs)
				return
			}
			assert.Equal(t, exitError, code)
			assert.Nil(t, s)
			assert.Contains(t, stderr.String(), tt.wantErr)
			for _, hidden := range []string{"hunter2", "token", tt.path} {
				assert.NotContains(t, stderr.String(), hidden)
			}
		})
	}
}

// A baseline URL that cannot be used stops the run; it never becomes an empty baseline.
func TestRunBaselineURL(t *testing.T) {
	rpc := paddingRPC(t, 91406, 50000)
	defer rpc.Close()
	tests := []struct{ name, baseline, wantErr string }{
		{"plain http", "http://example.invalid/baseline.json?token=hunter2", "Error: --baseline http://example.invalid uses plain http"},
		{"plain http in capitals", "HTTP://example.invalid/baseline.json", "uses plain http"},
		{"nothing listening", "https://127.0.0.1:1/baseline.json?token=hunter2", "Error downloading baseline from https://127.0.0.1:1: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"--baseline", tt.baseline, "--new", "testdata/snapshot_testnet.json", "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tt.wantErr)
			assert.NotContains(t, stderr.String(), "hunter2")
			assert.NotContains(t, stderr.String(), "empty baseline")
		})
	}
}
