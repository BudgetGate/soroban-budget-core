package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	rpcURL := os.Getenv("HELPER_RPC_URL")
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(a, "http://") || strings.HasPrefix(a, "https://") {
			rpcURL = a
			break
		}
	}
	if rpcURL != "" {
		resp, err := http.Post(rpcURL, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"getNetwork"}`))
		if err != nil {
			os.Exit(2)
		}
		_ = resp.Body.Close()
	}
	if os.Getenv("HELPER_EXIT") == "1" {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestIgnoreFlag(t *testing.T) {
	f := ignoreFlag{}
	require.NoError(t, f.Set("sendTransaction.transaction"))
	require.NoError(t, f.Set("getTransaction.hash"))
	assert.Contains(t, f.String(), "sendTransaction")
	assert.Error(t, f.Set("bad"))
	assert.Error(t, f.Set(".param"))
	assert.Error(t, f.Set("method."))
}

func TestRun_ValidationErrors(t *testing.T) {
	dir := t.TempDir()
	outFile := filepath.Join(dir, "out.json")
	fOut, err := os.CreateTemp(dir, "stdout")
	require.NoError(t, err)
	defer fOut.Close()
	fErr, err := os.CreateTemp(dir, "stderr")
	require.NoError(t, err)
	defer fErr.Close()

	assert.Equal(t, 2, run([]string{"-bad-flag"}, fOut, fErr))
	assert.Equal(t, 2, run([]string{"-name", "x", "-out", outFile}, fOut, fErr))
	assert.Equal(t, 2, run([]string{"-name", "x", "--", "echo"}, fOut, fErr))
	assert.Equal(t, 2, run([]string{"-name", "x", "-out", outFile, "--", "definitely-nonexistent-binary-12345"}, fOut, fErr))
}

func TestRun_RecordsSuccessfulAndRegressionRuns(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"passphrase":"Test SDF Network ; September 2015","protocolVersion":30}}`))
	}))
	defer upstream.Close()

	dir := t.TempDir()
	fOut, err := os.CreateTemp(dir, "stdout")
	require.NoError(t, err)
	defer fOut.Close()
	fErr, err := os.CreateTemp(dir, "stderr")
	require.NoError(t, err)
	defer fErr.Close()

	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("HELPER_RPC_URL", "")
	// Pass {rpc} via command arg? Helper reads HELPER_RPC_URL; let's also pass {rpc} as an unused arg to exercise replacement.
	// Wait: helper needs the replaced {rpc} URL. Let's use `sh`? No, Windows! Instead, pass {rpc} as arg and read os.Args after `--`?
	// `go test` won't allow unknown flags, so pass `-args {rpc}` or set HELPER_RPC_URL. Even simpler: `go test -test.run=^TestHelperProcess$` ignores extra non-flag args!
	outZero := filepath.Join(dir, "zero.json")
	exe, err := os.Executable()
	require.NoError(t, err)

	// Re-check: let's have TestHelperProcess check os.Args for http://
	code := run([]string{
		"-upstream", upstream.URL,
		"-name", "zero",
		"-out", outZero,
		"-notes", "test note",
		"-ignore", "sendTransaction.transaction",
		"--", exe, "-test.run=^TestHelperProcess$", "{rpc}",
	}, fOut, fErr)
	assert.Equal(t, 0, code)
	raw, err := os.ReadFile(outZero)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Equal(t, "zero", doc["name"])
	assert.Equal(t, "Test SDF Network ; September 2015", doc["network"])

	// Exit 1 (regression) is also recorded.
	t.Setenv("HELPER_EXIT", "1")
	outOne := filepath.Join(dir, "one.json")
	code = run([]string{
		"-upstream", upstream.URL,
		"-name", "one",
		"-out", outOne,
		"--", exe, "-test.run=^TestHelperProcess$", "{rpc}",
	}, fOut, fErr)
	assert.Equal(t, 0, code)
	_, err = os.Stat(outOne)
	assert.NoError(t, err)
	t.Setenv("HELPER_EXIT", "")

	// Exit 2 from child command should not write output.
	outTwo := filepath.Join(dir, "two.json")
	code = run([]string{
		"-upstream", upstream.URL,
		"-name", "two",
		"-out", outTwo,
		"--", "go", "tool", "nonexistent-tool-xyz",
	}, fOut, fErr)
	assert.Equal(t, 2, code)
	_, err = os.Stat(outTwo)
	assert.True(t, os.IsNotExist(err))

	// Save failure (non-existent directory) returns 2.
	code = run([]string{
		"-upstream", upstream.URL,
		"-name", "badout",
		"-out", filepath.Join(dir, "missing", "dir", "out.json"),
		"--", exe, "-test.run=^TestHelperProcess$", "{rpc}",
	}, fOut, fErr)
	assert.Equal(t, 2, code)

	// ProbeNetwork failure when upstream returns 500 returns 2.
	badUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer badUpstream.Close()
	code = run([]string{
		"-upstream", badUpstream.URL,
		"-name", "badprobe",
		"-out", filepath.Join(dir, "badprobe.json"),
		"--", exe, "-test.run=^TestHelperProcess$", "{rpc}",
	}, fOut, fErr)
	assert.Equal(t, 2, code)
}
