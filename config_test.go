package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunConfigFilePrecedence(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
		return p
	}
	base := write("base.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`)
	same := write("same.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":1000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`)
	regressed := write("regressed.json", `{"schema_version":"2.0","functions":[{"name":"f","cpu_instructions":2000,"read_bytes":144,"write_bytes":0,"read_entries":2,"write_entries":0}]}`)

	rpc := paddingRPC(t, 1000, 50000)
	defer rpc.Close()

	t.Run("config supplies options", func(t *testing.T) {
		cfg := write("cfg.json", `{"baseline":"`+base+`","new":"`+same+`","rpc-url":"`+rpc.URL+`"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
		assert.Contains(t, stdout.String(), "| f | CPUInstructions | 1000 | 1000 |")
	})

	t.Run("flag wins over config", func(t *testing.T) {
		cfg := write("cfg2.json", `{"baseline":"`+base+`","new":"`+regressed+`","max-delta-pct":200,"rpc-url":"`+rpc.URL+`"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg, "--max-delta-pct", "5"}, &stdout, &stderr)
		assert.Equal(t, exitRegression, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
		assert.Contains(t, stdout.String(), "❌ REGRESSION")
	})

	t.Run("config wins over default", func(t *testing.T) {
		cfg := write("cfg3.json", `{"baseline":"`+base+`","new":"`+regressed+`","max-delta-pct":200,"rpc-url":"`+rpc.URL+`"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	})

	t.Run("default config file auto picked up", func(t *testing.T) {
		cwd, err := os.Getwd()
		require.NoError(t, err)
		tmp := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(tmp, "testdata"), 0o755))
		for _, name := range []string{"getledgerentries_config.json", "getnetwork.json"} {
			b, err := os.ReadFile(filepath.Join(cwd, "testdata", name))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(tmp, "testdata", name), b, 0o644))
		}
		require.NoError(t, os.Chdir(tmp))
		t.Cleanup(func() { _ = os.Chdir(cwd) })
		require.NoError(t, os.WriteFile(".budgetgate.json", []byte(`{"baseline":"`+base+`","new":"`+same+`","rpc-url":"`+rpc.URL+`"}`), 0o644))
		var stdout, stderr bytes.Buffer
		got := run(nil, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
		assert.Contains(t, stderr.String(), "Using config file .budgetgate.json")
	})

	t.Run("explicit config does not print auto message", func(t *testing.T) {
		cfg := write("explicit.json", `{"baseline":"`+base+`","new":"`+same+`","rpc-url":"`+rpc.URL+`"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
		assert.NotContains(t, stderr.String(), "Using config file")
	})

	t.Run("unknown key exits 2 and names it", func(t *testing.T) {
		cfg := write("badkey.json", `{"basline":"x"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), `Unknown config key "basline"`)
		assert.Contains(t, stderr.String(), cfg)
	})

	t.Run("wrong type exits 2 and names it", func(t *testing.T) {
		cfg := write("badtype.json", `{"max-delta-pct":"ten"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), `Config key "max-delta-pct"`)
		assert.Contains(t, stderr.String(), "must be a number")
	})

	t.Run("wrong bool type exits 2 and names it", func(t *testing.T) {
		cfg := write("badbool.json", `{"fail-on-cap-warning":"yes"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), `Config key "fail-on-cap-warning"`)
	})

	t.Run("secret key in config is rejected", func(t *testing.T) {
		cfg := write("secret.json", `{"budget-gate-secret-key":"SNOPE"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), "not allowed")
		assert.NotContains(t, stderr.String(), "SNOPE")
	})

	t.Run("rpc url with credentials warns and suggests env", func(t *testing.T) {
		cfg := write("urlkey.json", `{"baseline":"`+base+`","new":"`+same+`","rpc-url":"`+rpc.URL+`?apikey=SECRET"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
		assert.Contains(t, stderr.String(), "Warning:")
		assert.Contains(t, stderr.String(), rpcURLEnv)
		assert.NotContains(t, stderr.String(), "SECRET")
	})

	t.Run("missing explicit config exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", filepath.Join(dir, "nope.json")}, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), "Error reading config")
	})

	t.Run("malformed config exits 2 and names file", func(t *testing.T) {
		cfg := write("badjson.json", `{not json}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitError, got)
		assert.Contains(t, stderr.String(), "Error reading config")
		assert.Contains(t, stderr.String(), cfg)
	})

	t.Run("config can disable cap warnings for offline run", func(t *testing.T) {
		cfg := write("offline.json", `{"baseline":"`+base+`","new":"`+same+`","cap-warning-pct":0,"rpc-url":"http://127.0.0.1:1"}`)
		var stdout, stderr bytes.Buffer
		got := run([]string{"--config", cfg}, &stdout, &stderr)
		assert.Equal(t, exitOK, got, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	})
}
