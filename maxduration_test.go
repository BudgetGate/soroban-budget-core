package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stretchr/testify/assert"
)

// stallingRPC answers like f until the nth request (from 1) for method, which never gets an answer.
func stallingRPC(t *testing.T, f *execRPC, method string, nth int) *httptest.Server {
	inner := f.serve()
	t.Cleanup(inner.Close)
	done := make(chan struct{})
	seen := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var req struct {
			Method string `json:"method"`
		}
		assert.NoError(t, json.Unmarshal(body, &req))
		if req.Method == method {
			// Core sends one request at a time, so seen needs no lock.
			if seen++; seen >= nth {
				select {
				case <-r.Context().Done():
				case <-done:
				}
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		inner.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(func() { close(done) })
	return ts
}

func TestMaxDuration(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	t.Setenv(secretKeyEnv, kp.Seed())
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	call := func(name string) string {
		return `{"name": "` + name + `", "fixture_id": "t-` + name + `", "xdr": "` + transferEnvelope(t, kp) + `"}`
	}
	fixture := writeFile(t, dir, "fixture.json", "["+call("first")+","+call("second")+"]")

	tests := []struct {
		name, method string
		nth          int
		execute      bool
		want         []string
		notWant      string
	}{
		{"reading caps", "getLedgerEntries", 1, false, []string{"no call was measured, reading the network caps was in progress"}, "submitted"},
		// Each call is simulated twice, so the third simulation belongs to the second call.
		{"measuring", "simulateTransaction", 3, false, []string{`1 of 2 calls were measured, measuring "second" was in progress`}, "submitted"},
		{"measuring before execution", "simulateTransaction", 3, true, []string{`measuring "second" was in progress; no transaction was submitted`}, "may still be applied"},
		{"executing", "getTransaction", 1, true, []string{`2 of 2 calls were measured, executing "first" was in progress; submitted transactions may still be applied`, "first: tx af658c97db23"}, "Failed to execute"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
				sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
			ts := stallingRPC(t, f, tt.method, tt.nth)
			out := filepath.Join(dir, strings.ReplaceAll(tt.name, " ", "_")+".json")
			limit := "500ms"
			if tt.execute {
				limit = "1500ms" // the first getTransaction comes one second after submission
			}
			args := []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL, "--output-json", out, "--max-duration", limit}
			if tt.execute {
				args = append(args, "--execute")
			}
			var stdout, stderr strings.Builder
			start := time.Now()
			assert.Equal(t, exitError, run(context.Background(), args, strings.NewReader(""), &stdout, &stderr))
			assert.Less(t, time.Since(start), 10*time.Second)
			assert.Empty(t, stdout.String())
			assert.NoFileExists(t, out)
			for _, want := range append(tt.want, "The run took longer than --max-duration "+limitText(limit)) {
				assert.Contains(t, stderr.String(), want)
			}
			assert.NotContains(t, stderr.String(), tt.notWant)
		})
	}
}

func limitText(s string) string {
	d, _ := time.ParseDuration(s)
	return d.String()
}

func TestMaxDuration_Values(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	for _, tt := range []struct {
		value string
		code  int
		want  string
	}{{"5m", exitOK, ""}, {"0", exitOK, ""}, {"-1s", exitError, "--max-duration must not be negative."}, {"5", exitError, "max-duration"}} {
		t.Run(tt.value, func(t *testing.T) {
			var stdout, stderr strings.Builder
			code := run(context.Background(), []string{"--baseline", base, "--new", base, "--cap-warning-pct", "0", "--max-duration", tt.value}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.code, code, stderr.String())
			assert.Contains(t, stderr.String(), tt.want)
		})
	}
}
