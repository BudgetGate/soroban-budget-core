package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --quiet and --verbose change only what goes to stderr (#208).
func TestRunQuietAndVerbose(t *testing.T) {
	rpc := paddingRPC(t, 91406, 50000)
	defer rpc.Close()
	dir := t.TempDir()
	xdr := validFixtureXDR(t)
	fixture := filepath.Join(dir, "fixture.json")
	require.NoError(t, os.WriteFile(fixture, []byte(`[{"name": "f", "fixture_id": "t", "xdr": "`+xdr+`"}]`), 0o644))
	// A path and a query that must never be printed, even with --verbose.
	rpcURL := rpc.URL + "/private-path?apikey=secret123"
	// --allow-removed (with --fail-on-removed) naming a function that was not removed gives a warning in every mode.
	base := []string{"--fixture", fixture, "--rpc-url", rpcURL, "--allow-removed", "nothing", "--fail-on-removed"}
	progress := []string{"Reading network caps from ", "Simulating transactions from fixture via ", "Measuring 1/1: f...", "Measured 1/1: f in ", "Measured 1 call in ", "No --baseline: comparing against an empty baseline."}
	warning := `Warning: --allow-removed names "nothing", which was not removed.`
	measured := regexp.MustCompile(`measured [0-9TZ:-]+`)

	runMode := func(extra ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(slices.Clone(base), extra...), strings.NewReader(""), &stdout, &stderr)
		return code, measured.ReplaceAllString(stdout.String(), "measured <time>"), stderr.String()
	}
	wantCode, wantStdout, defaultErr := runMode()
	for _, line := range progress {
		assert.Contains(t, defaultErr, line)
	}
	assert.Contains(t, defaultErr, warning)
	assert.NotContains(t, defaultErr, "RPC simulateTransaction to ")

	tests := []struct {
		name  string
		flags []string
		check func(t *testing.T, stderr string)
	}{
		{"quiet", []string{"--quiet"}, func(t *testing.T, stderr string) {
			for _, line := range progress {
				assert.NotContains(t, stderr, line)
			}
			assert.Contains(t, stderr, warning, "warnings stay")
		}},
		{"verbose", []string{"--verbose"}, func(t *testing.T, stderr string) {
			for _, line := range progress {
				assert.Contains(t, stderr, line)
			}
			assert.Contains(t, stderr, warning)
			host := strings.TrimPrefix(rpc.URL, "http://")
			for _, method := range []string{"getLedgerEntries", "simulateTransaction"} {
				assert.Regexp(t, regexp.MustCompile(`(?m)^RPC `+method+` to `+regexp.QuoteMeta(host)+`: [0-9.]+(ms|s), (latest ledger \d+|no ledger reported)$`), stderr)
			}
			for _, secret := range []string{"private-path", "apikey", "secret123", xdr} {
				assert.NotContains(t, stderr, secret)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runMode(tt.flags...)
			assert.Equal(t, wantCode, code)
			assert.Equal(t, wantStdout, stdout, "stdout is the same in every mode")
			tt.check(t, stderr)
		})
	}

	t.Run("both", func(t *testing.T) {
		code, stdout, stderr := runMode("--quiet", "--verbose")
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "Use only one of --quiet and --verbose.")
	})
}

func TestReportedLedger(t *testing.T) {
	tests := []struct{ body, want string }{
		{`{"jsonrpc":"2.0","id":1,"result":{"latestLedger":123}}`, "latest ledger 123"},
		{`{"jsonrpc":"2.0","id":1,"result":{"sequence":456,"protocolVersion":30}}`, "ledger 456"},
		{`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"x"}}`, "no ledger reported"},
		{`not json`, "no ledger reported"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, reportedLedger([]byte(tt.body)), tt.body)
	}
}

// A config file found on its own is announced on stderr, except with --quiet, from either source.
func TestConfigQuiet(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		args         []string
		want         bool
	}{
		{"not quiet", `{}`, nil, false},
		{"quiet on the command line", `{}`, []string{"--quiet"}, true},
		{"quiet in the config file", `{"quiet": true}`, nil, true},
		{"the command line wins", `{"quiet": true}`, []string{"--quiet=false"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fs, _ := newFlagSet()
			fs.SetOutput(io.Discard)
			require.NoError(t, fs.Parse(tt.args))
			var raw map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(tt.config), &raw))
			visited := map[string]bool{}
			fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
			assert.Equal(t, tt.want, configQuiet(fs, raw, visited))
		})
	}
}
