package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSnapshot_StrictInput(t *testing.T) {
	tests := []struct {
		name    string
		json    string
		wantErr string
	}{
		{name: "trailing second value", json: `{"schema_version":"2.0","functions":[]} {"schema_version":"1.0"}`, wantErr: "unexpected content after the JSON value"},
		{name: "trailing garbage", json: `{"schema_version":"2.0","functions":[]} garbage`, wantErr: "unexpected content after the JSON value"},
		{name: "trailing whitespace is fine", json: "{\"schema_version\":\"2.0\",\"functions\":[]}\n\t \n"},
		{name: "negative cpu", json: `{"schema_version":"2.0","functions":[{"name":"a","cpu_instructions":-1}]}`, wantErr: "cpu_instructions must not be negative"},
		{name: "negative read bytes", json: `{"schema_version":"2.0","functions":[{"name":"a","read_bytes":-1}]}`, wantErr: "read_bytes must not be negative"},
		{name: "negative write bytes", json: `{"schema_version":"2.0","functions":[{"name":"a","write_bytes":-1}]}`, wantErr: "write_bytes must not be negative"},
		{name: "negative memory", json: `{"schema_version":"2.0","functions":[{"name":"a","memory_bytes":-1}]}`, wantErr: "memory_bytes must not be negative"},
		{name: "negative read entries", json: `{"schema_version":"2.0","functions":[{"name":"a","read_entries":-1}]}`, wantErr: "read_entries must not be negative"},
		{name: "negative write entries", json: `{"schema_version":"2.0","functions":[{"name":"a","write_entries":-1}]}`, wantErr: "write_entries must not be negative"},
		{name: "negative pct of cap", json: `{"schema_version":"2.0","functions":[{"name":"a","pct_of_network_cap":-0.5}]}`, wantErr: "pct_of_network_cap must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := ParseSnapshot(strings.NewReader(tt.json))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, s)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, s)
		})
	}
}

// A bad fixture is rejected offline, before any RPC call.
func TestRun_InvalidFixtureExitsBeforeNetwork(t *testing.T) {
	dir := t.TempDir()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	valid := validFixtureXDR(t)

	var hits atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	tests := []struct {
		name    string
		fixture string
		wantErr string
	}{
		{name: "empty name", fixture: `[{"name": "", "fixture_id": "a", "xdr": "` + valid + `"}]`, wantErr: "has an empty name"},
		{name: "empty fixture_id", fixture: `[{"name": "a", "fixture_id": "", "xdr": "` + valid + `"}]`, wantErr: "has an empty fixture_id"},
		{name: "duplicate fixture_id", fixture: `[{"name": "a", "fixture_id": "x", "xdr": "` + valid + `"}, {"name": "b", "fixture_id": "x", "xdr": "` + valid + `"}]`, wantErr: `more than one entry with fixture_id "x"`},
		{name: "trailing JSON value", fixture: `[{"name": "a", "fixture_id": "a", "xdr": "` + valid + `"}] {"extra": true}`, wantErr: "unexpected content after the JSON value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := writeFile(t, dir, "fixture.json", tt.fixture)
			var stdout, stderr strings.Builder
			code := run(context.Background(), []string{"--baseline", base, "--fixture", fixture, "--rpc-url", ts.URL}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), tt.wantErr)
			assert.Zero(t, hits.Load(), "no network call is made for an invalid fixture")
		})
	}
}

func TestRun_EmptyFunctionNames(t *testing.T) {
	dir := t.TempDir()
	baseline := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": [
		{"name": "", "cpu_instructions": 999},
		{"name": "f", "cpu_instructions": 1000}
	]}`)
	newSnap := writeFile(t, dir, "new.json", `{"schema_version": "2.0", "functions": [{"name": "f", "cpu_instructions": 1000}]}`)

	t.Run("baseline warns and drops", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", baseline, "--new", newSnap, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		assert.Contains(t, stderr.String(), "Warning: the baseline has a function with an empty name")
		assert.Contains(t, stdout.String(), "| f | CPUInstructions | 1000 | 1000 |")
		assert.NotContains(t, stdout.String(), "|  |")
	})

	t.Run("new snapshot exits 2", func(t *testing.T) {
		bad := writeFile(t, dir, "bad-new.json", `{"schema_version": "2.0", "functions": [{"name": "", "cpu_instructions": 1000}]}`)
		var stdout, stderr strings.Builder
		code := run(context.Background(), []string{"--baseline", newSnap, "--new", bad, "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitError, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "New snapshot has a function with an empty name")
	})
}
