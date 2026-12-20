package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFixtureProgressSerial checks the per-entry progress lines, timing and closing line of a
// serial fixture run, and that the report on stdout still starts the same way.
func TestFixtureProgressSerial(t *testing.T) {
	dir := t.TempDir()
	empty := writeFile(t, dir, "empty.json", `{"schema_version":"2.0","functions":[]}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name":"balance_check","fixture_id":"t1","xdr":"entry-a"},{"name":"transfer_to_contract","fixture_id":"t2","xdr":"entry-b"}]`)
	rpc := fixtureRPC(t, 91406, 50000, nil, nil)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", empty, "--fixture", fixture, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	assert.True(t, strings.Contains(stdout.String(), "| Function | Metric |"))
	stderrText := stderr.String()
	wants := []string{
		"Simulating transactions from fixture via ",
		"Measuring 1/2: balance_check...",
		"Measured 1/2: balance_check in ",
		"Measuring 2/2: transfer_to_contract...",
		"Measured 2/2: transfer_to_contract in ",
		"Measured 2 calls in ",
	}
	pos := -1
	for _, want := range wants {
		i := strings.Index(stderrText, want)
		require.NotEqual(t, -1, i, "missing %q in stderr:\n%s", want, stderrText)
		assert.Greater(t, i, pos, "%q is out of order in stderr:\n%s", want, stderrText)
		pos = i
	}
}

func TestFixtureProgressHidesURLPathAndQuery(t *testing.T) {
	dir := t.TempDir()
	empty := writeFile(t, dir, "empty.json", `{"schema_version":"2.0","functions":[]}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name":"f","fixture_id":"t","xdr":"entry-a"}]`)
	rpc := fixtureRPC(t, 91406, 50000, nil, nil)
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", empty, "--fixture", fixture, "--rpc-url", rpc.URL + "/SECRET-PATH?api-key=SECRET-QUERY"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	assert.NotContains(t, stderr.String(), "SECRET-PATH")
	assert.NotContains(t, stderr.String(), "SECRET-QUERY")
	assert.NotContains(t, stdout.String(), "SECRET-PATH")
	assert.NotContains(t, stdout.String(), "SECRET-QUERY")
}

// TestFixtureProgressRetry: a ledger closing between the two simulations prints why core measures
// again and which attempt it is on.
func TestFixtureProgressRetry(t *testing.T) {
	dir := t.TempDir()
	empty := writeFile(t, dir, "empty.json", `{"schema_version":"2.0","functions":[]}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name":"f","fixture_id":"t","xdr":"entry-a"}]`)
	var calls atomic.Int64
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		default:
			n := calls.Add(1)
			ledger, actual := int64(100), int64(101)
			if n == 1 {
				actual = 100
			}
			if n == 2 {
				ledger, actual = 101, 101
			}
			if n >= 3 {
				ledger = 101
			}
			txData, err := xdr.MarshalBase64(xdr.SorobanTransactionData{Resources: xdr.SorobanResources{
				Instructions:  xdr.Uint32(actual + req.Params.ResourceConfig.InstructionLeeway),
				DiskReadBytes: 144,
				WriteBytes:    52,
			}})
			require.NoError(t, err)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":%d}}`, txData, ledger)
		}
	}))
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", empty, "--fixture", fixture, "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitOK, code, stderr.String())
	assert.Contains(t, stderr.String(), "Ledger closed between simulations for f; measuring again (attempt 2/3)...")
	assert.Contains(t, stderr.String(), "Measured 1/1: f in ")
	assert.Equal(t, int64(4), calls.Load())
}

// TestSimConcurrencyOrder forces the fake RPC to complete in reverse order and checks that the
// snapshot and report still follow fixture order, and that serial and concurrent output agree.
func TestSimConcurrencyOrder(t *testing.T) {
	dir := t.TempDir()
	empty := writeFile(t, dir, "empty.json", `{"schema_version":"2.0","functions":[]}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name":"a","fixture_id":"a","xdr":"entry-a"},{"name":"b","fixture_id":"b","xdr":"entry-b"},{"name":"c","fixture_id":"c","xdr":"entry-c"}]`)
	delays := map[string]time.Duration{"entry-a": 120 * time.Millisecond, "entry-b": 60 * time.Millisecond}
	log := &completionLog{}
	rpc := fixtureRPC(t, 91406, 50000, delays, log)
	defer rpc.Close()

	serialOut := filepath.Join(dir, "serial.json")
	var serialStdout, serialStderr bytes.Buffer
	serialCode := run(context.Background(), []string{"--baseline", empty, "--fixture", fixture, "--rpc-url", rpc.URL, "--sim-concurrency", "1", "--output-json", serialOut}, strings.NewReader(""), &serialStdout, &serialStderr)
	require.Equal(t, exitOK, serialCode, serialStderr.String())
	serialLog := log.snapshot()
	require.Equal(t, []string{"entry-a", "entry-b", "entry-c"}, serialLog, "serial completion order")

	// Reset the completion log for the concurrent run.
	log.reset()
	concurrentOut := filepath.Join(dir, "concurrent.json")
	var concurrentStdout, concurrentStderr bytes.Buffer
	concurrentCode := run(context.Background(), []string{"--baseline", empty, "--fixture", fixture, "--rpc-url", rpc.URL, "--sim-concurrency", "3", "--output-json", concurrentOut}, strings.NewReader(""), &concurrentStdout, &concurrentStderr)
	require.Equal(t, exitOK, concurrentCode, concurrentStderr.String())
	assert.Equal(t, []string{"entry-c", "entry-b", "entry-a"}, log.snapshot(), "concurrent completion order should be reversed by the delays")
	// Each run is measured at its own time, which the header shows.
	assert.Equal(t, measuredNow.ReplaceAllString(serialStdout.String(), "measured <now> ("), measuredNow.ReplaceAllString(concurrentStdout.String(), "measured <now> ("), "report bytes must not depend on completion order")

	read := func(path string) *Snapshot {
		t.Helper()
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		s, err := ParseSnapshot(bytes.NewReader(b))
		require.NoError(t, err)
		return s
	}
	serialSnap, concurrentSnap := read(serialOut), read(concurrentOut)
	// generated_at is the only field expected to differ between two runs.
	serialSnap.GeneratedAt, concurrentSnap.GeneratedAt = "", ""
	assert.Equal(t, serialSnap, concurrentSnap)
	var names []string
	for _, fn := range concurrentSnap.Functions {
		names = append(names, fn.Name)
	}
	assert.Equal(t, []string{"a", "b", "c"}, names, "snapshot functions follow fixture order")
}

func TestSimConcurrencyInvalid(t *testing.T) {
	dir := t.TempDir()
	snap := writeFile(t, dir, "snap.json", `{"schema_version":"2.0","functions":[]}`)
	for _, v := range []string{"0", "-1", "9", "abc"} {
		t.Run(v, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"--baseline", snap, "--new", snap, "--cap-warning-pct", "0", "--sim-concurrency", v}, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, exitError, code)
			assert.Empty(t, stdout.String())
			assert.Contains(t, stderr.String(), "sim-concurrency")
		})
	}
}

// TestSimConcurrencyFailure: the first failed entry cancels the rest; stderr names the failing
// entry and stdout stays empty, as with a serial run.
func TestSimConcurrencyFailure(t *testing.T) {
	dir := t.TempDir()
	empty := writeFile(t, dir, "empty.json", `{"schema_version":"2.0","functions":[]}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name":"ok1","fixture_id":"1","xdr":"entry-ok1"},{"name":"bad","fixture_id":"2","xdr":"entry-bad"},{"name":"ok2","fixture_id":"3","xdr":"entry-ok2"},{"name":"ok3","fixture_id":"4","xdr":"entry-ok3"}]`)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Transaction    string `json:"transaction"`
				ResourceConfig struct {
					InstructionLeeway int64 `json:"instructionLeeway"`
				} `json:"resourceConfig"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "getLedgerEntries":
			w.Write(capturedFile(t, "getledgerentries_config.json"))
		case "getNetwork":
			w.Write(capturedFile(t, "getnetwork.json"))
		case "getVersionInfo":
			w.WriteHeader(http.StatusNotFound)
		default:
			if req.Params.Transaction == "entry-bad" {
				w.WriteHeader(http.StatusInternalServerError)
				w.Write([]byte("simulation failed"))
				return
			}
			time.Sleep(100 * time.Millisecond)
			txData, err := xdr.MarshalBase64(xdr.SorobanTransactionData{Resources: xdr.SorobanResources{
				Instructions:  xdr.Uint32(1000 + req.Params.ResourceConfig.InstructionLeeway),
				DiskReadBytes: 144,
				WriteBytes:    52,
			}})
			require.NoError(t, err)
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"transactionData":%q,"minResourceFee":"1000","latestLedger":1}}`, txData)
		}
	}))
	defer rpc.Close()

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--baseline", empty, "--fixture", fixture, "--rpc-url", rpc.URL, "--sim-concurrency", "2"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "Failed to measure resources for bad")
}
