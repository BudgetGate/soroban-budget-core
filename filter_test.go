package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterFixtures(t *testing.T) {
	fixtures := []FixtureEntry{{Name: "f"}, {Name: "foo"}, {Name: "bar_v2"}, {Name: "baz"}, {Name: "a[b"}}
	names := func(entries []FixtureEntry) []string {
		out := make([]string, len(entries))
		for i, f := range entries {
			out[i] = f.Name
		}
		return out
	}

	tests := []struct {
		name    string
		fixture []FixtureEntry
		only    []string
		skip    []string
		want    []string
		wantErr string
	}{
		{name: "no filters keeps all", fixture: fixtures, want: []string{"f", "foo", "bar_v2", "baz", "a[b"}},
		{name: "exact only", fixture: fixtures, only: []string{"foo"}, want: []string{"foo"}},
		{name: "prefix pattern", fixture: fixtures, only: []string{"foo*"}, want: []string{"foo"}},
		{name: "suffix pattern", fixture: fixtures, only: []string{"*_v2"}, want: []string{"bar_v2"}},
		{name: "single character pattern", fixture: fixtures, only: []string{"ba?"}, want: []string{"baz"}},
		{name: "character class", fixture: fixtures, only: []string{"ba[rz]*"}, want: []string{"bar_v2", "baz"}},
		{name: "repeated only", fixture: fixtures, only: []string{"foo", "baz*"}, want: []string{"foo", "baz"}},
		{name: "skip pattern", fixture: fixtures, skip: []string{"foo*"}, want: []string{"f", "bar_v2", "baz", "a[b"}},
		{name: "only and skip", fixture: fixtures, only: []string{"ba*"}, skip: []string{"*_v2"}, want: []string{"baz"}},
		{name: "exact name with pattern character", fixture: fixtures, only: []string{"a[b"}, want: []string{"a[b"}},
		{name: "blob pattern matches slashes", fixture: []FixtureEntry{{Name: "a/b"}}, only: []string{"a*"}, want: []string{"a/b"}},
		{name: "only matches nothing", fixture: fixtures, only: []string{"missing"}, wantErr: `--only pattern "missing" matches no fixture call`},
		{name: "skip matches nothing", fixture: fixtures, skip: []string{"missing"}, wantErr: `--skip pattern "missing" matches no fixture call`},
		{name: "invalid only pattern", fixture: fixtures, only: []string{"["}, wantErr: `invalid --only pattern "[":`},
		{name: "invalid skip pattern", fixture: fixtures, skip: []string{"["}, wantErr: `invalid --skip pattern "[":`},
		{name: "only and skip leave nothing", fixture: fixtures, only: []string{"foo"}, skip: []string{"foo*"}, wantErr: "select no fixture calls"},
		{name: "empty fixture with filter", fixture: nil, only: []string{"foo"}, wantErr: `--only pattern "foo" matches no fixture call`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := filterFixtures(tt.fixture, tt.only, tt.skip)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, names(got))
		})
	}
}

func TestFilterFunctions(t *testing.T) {
	funcs := []FunctionCost{{Name: "b", CPUInstructions: 1}, {Name: "a", CPUInstructions: 2}, {Name: "stale", CPUInstructions: 3}}
	got := filterFunctions(funcs, []string{"a", "b*"}, nil)
	require.Len(t, got, 2)
	assert.Equal(t, "b", got[0].Name)
	assert.Equal(t, "a", got[1].Name)
	got = filterFunctions(funcs, []string{"*"}, []string{"b"})
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Name)
	assert.Equal(t, "stale", got[1].Name)
	assert.Equal(t, funcs, filterFunctions(funcs, nil, nil))
}

// filteringRPC answers like paddingRPC and counts simulateTransaction requests, so a run that
// rejects a filter can be checked for having measured nothing.
func filteringRPC(t *testing.T, simulates *atomic.Int64) *httptest.Server {
	pad := paddingRPC(t, 1000, 50_000)
	t.Cleanup(pad.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.Unmarshal(raw, &req))
		if req.Method == "simulateTransaction" {
			simulates.Add(1)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		pad.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunFilterFixtures(t *testing.T) {
	dir := t.TempDir()
	fixture := writeFile(t, dir, "fixture.json", `[
		{"name": "alpha", "fixture_id": "1", "xdr": "AAAA"},
		{"name": "beta", "fixture_id": "2", "xdr": "AAAA"},
		{"name": "gamma", "fixture_id": "3", "xdr": "AAAA"}
	]`)
	// alpha and beta are in the fixture; stale is only in the baseline.
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "network": "testnet", "generated_at": "2026-11-09T00:00:00Z", "functions": [
		{"name": "alpha", "cpu_instructions": 990, "read_bytes": 144, "write_bytes": 52, "read_entries": 0, "write_entries": 0},
		{"name": "beta", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 52, "read_entries": 0, "write_entries": 0},
		{"name": "stale", "cpu_instructions": 1000, "read_bytes": 144, "write_bytes": 0, "read_entries": 2, "write_entries": 0}
	]}`)

	t.Run("only measures and reports the selected call", func(t *testing.T) {
		var simulates atomic.Int64
		rpc := filteringRPC(t, &simulates)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--only", "a*"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Equal(t, int64(2), simulates.Load(), "one call is measured with two leeway simulations")
		assert.Contains(t, stdout.String(), "| alpha | CPUInstructions | 990 | 1000 |")
		assert.NotContains(t, stdout.String(), "| beta |")
		assert.NotContains(t, stdout.String(), "| gamma |")
		assert.NotContains(t, stdout.String(), "| stale |")
		assert.NotContains(t, stdout.String(), "REMOVED")
		assert.Contains(t, stdout.String(), "Measured 1 of 3 fixture calls; 2 skipped by --only/--skip.")
	})

	t.Run("skip leaves matching calls out", func(t *testing.T) {
		var simulates atomic.Int64
		rpc := filteringRPC(t, &simulates)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--skip", "beta"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Equal(t, int64(4), simulates.Load())
		assert.Contains(t, stdout.String(), "| alpha | CPUInstructions | 990 | 1000 |")
		assert.NotContains(t, stdout.String(), "| beta |")
		assert.Contains(t, stdout.String(), "| gamma |")
		assert.Contains(t, stdout.String(), "| stale | — | n/a | n/a | n/a | n/a | n/a | 🗑️ REMOVED |")
		assert.Contains(t, stdout.String(), "Measured 2 of 3 fixture calls; 1 skipped by --only/--skip.")
	})

	t.Run("selection leaving nothing exits 2 without simulating", func(t *testing.T) {
		var simulates atomic.Int64
		rpc := filteringRPC(t, &simulates)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--only", "alpha", "--skip", "alpha"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Equal(t, int64(0), simulates.Load())
		assert.Contains(t, stderr.String(), "select no fixture calls")
	})

	t.Run("unmatched filter exits 2 without simulating", func(t *testing.T) {
		var simulates atomic.Int64
		rpc := filteringRPC(t, &simulates)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--only", "missing"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Equal(t, int64(0), simulates.Load())
		assert.Contains(t, stderr.String(), `--only pattern "missing" matches no fixture call`)
	})

	t.Run("malformed pattern exits 2 without simulating", func(t *testing.T) {
		var simulates atomic.Int64
		rpc := filteringRPC(t, &simulates)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--skip", "["}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Equal(t, int64(0), simulates.Load())
		assert.Contains(t, stderr.String(), `invalid --skip pattern "[":`)
	})

	t.Run("output-json is refused for a filtered run", func(t *testing.T) {
		var simulates atomic.Int64
		rpc := filteringRPC(t, &simulates)
		out := filepath.Join(dir, "out.json")
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", rpc.URL, "--only", "a*", "--output-json", out}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Equal(t, int64(0), simulates.Load())
		assert.Contains(t, stderr.String(), "--output-json cannot be used with --only or --skip")
		_, err := os.Stat(out)
		assert.True(t, os.IsNotExist(err))
	})

	t.Run("filters need fixture", func(t *testing.T) {
		other := writeFile(t, dir, "new.json", `{"schema_version": "2.0", "functions": []}`)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", base, "--new", other, "--only", "a*"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "--only and --skip need --fixture.")
	})
}
