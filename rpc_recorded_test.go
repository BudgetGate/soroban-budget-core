package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type RecordedCall struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Response string       `json:"response"`
}

type RecordedSession struct {
	Date     string         `json:"date"`
	Network  string         `json:"network"`
	Protocol int            `json:"protocol"`
	Calls    []RecordedCall `json:"calls"`
}

func newRecordedRPCServer(t *testing.T) *httptest.Server {
	t.Helper()
	path := filepath.Join("testdata", "recorded_rpc.json")
	data, err := os.ReadFile(path)
	if err != nil {
		// Fallback default server if file missing
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK,
			)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		}))
	}

	var session RecordedSession
	require.NoError(t, json.Unmarshal(data, &session))

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req JSONRPCRequest
		err := json.NewDecoder(r.Body).Decode(&req)
		require.NoError(t, err)

		for _, c := range session.Calls {
			if c.Method == req.Method {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(c.Response))
				return
			}
		}

		t.Fatalf("request not recorded: method %s", req.Method)
	}))
}

func TestRecordedRPCServer_Runs(t *testing.T) {
	server := newRecordedRPCServer(t)
	defer server.Close()

	ctx := context.Background()
	body, err := postJSONRPC(ctx, server.URL, "getNetwork", nil)
	require.NoError(t, err)
	assert.Contains(t, string(body), "protocolVersion")
}

func TestRecordedRPCServer_UnrecordedFails(t *testing.T) {
	server := newRecordedRPCServer(t)
	defer server.Close()

	ctx := context.Background()
	// Expect failure via test helper assertion or panic on unrecorded request
	assert.Panics(t, func() {
		_, _ = postJSONRPC(ctx, server.URL, "unrecordedMethod", nil)
	})
}
