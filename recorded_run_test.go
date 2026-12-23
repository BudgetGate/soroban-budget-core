package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/budgetgate/soroban-budget-core/internal/recordedrpc"
	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests run the whole program, from the fixture to the report, against an RPC server that
// replays a run recorded from soroban-testnet (testdata/recorded/, made with cmd/recordrpc). The
// answers belong to each other because they came from one real run, and a request that was not
// recorded fails the test. See testdata/README.md for what each recording is.

// recordedRun is one complete run of the program against a recording.
type recordedRun struct {
	code           int
	stdout, stderr string
	rpc            *recordedrpc.Server
}

// runRecorded runs the program with args and --rpc-url pointing at the recording `name`.
func runRecorded(t *testing.T, name string, args ...string) recordedRun {
	t.Helper()
	t.Setenv(rpcURLEnv, "")
	srv := recordedrpc.LoadServer(t, filepath.Join("testdata", "recorded", name+".json"))
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append(args, "--rpc-url", srv.URL, "--ascii"), strings.NewReader(""), &stdout, &stderr)
	return recordedRun{code: code, stdout: stdout.String(), stderr: stderr.String(), rpc: srv}
}

// A run whose measured costs equal the baseline's reports no change and exits 0.
func TestRecordedRun_NoChange(t *testing.T) {
	got := runRecorded(t, "measure-fixture",
		"--baseline", filepath.Join("testdata", "snapshot_testnet.json"),
		"--fixture", filepath.Join("testdata", "fixture.json"))

	assert.Equal(t, exitOK, got.code, got.stderr)
	assert.Contains(t, got.stdout, "**No changes, 2 unchanged** (2 functions)")
	assert.Contains(t, got.stdout, "| balance_check        | CPUInstructions | 91406    | 91406 ")
	assert.NotContains(t, got.stdout, "REGRESSION")
	assert.Empty(t, got.rpc.Unused(), "every recorded call is part of this run")
}

// The same recorded measurement against a baseline that was cheaper is a regression: exit 1 and the
// rows say which metric grew.
func TestRecordedRun_Regression(t *testing.T) {
	var base map[string]any
	raw, err := os.ReadFile(filepath.Join("testdata", "snapshot_testnet.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &base))
	for _, f := range base["functions"].([]any) {
		fn := f.(map[string]any)
		if fn["name"] == "transfer_to_contract" {
			fn["cpu_instructions"] = 100_000 // the recorded run measures 217,604
		}
	}
	out, err := json.Marshal(base)
	require.NoError(t, err)
	baseline := filepath.Join(t.TempDir(), "cheaper.json")
	require.NoError(t, os.WriteFile(baseline, out, 0o644))

	got := runRecorded(t, "measure-fixture",
		"--baseline", baseline,
		"--fixture", filepath.Join("testdata", "fixture.json"))

	assert.Equal(t, exitRegression, got.code, got.stderr)
	assert.Contains(t, got.stdout, "**1 regressed, 1 unchanged** (2 functions)")
	assert.Contains(t, got.stdout, "Regression reasons:\n- transfer_to_contract CPUInstructions: +117.60% > 10% (--max-delta-pct)")
	assert.Contains(t, got.stdout, "| 100000   | 217604 | 117604 | 117.60%  | 0.05%    | REGRESSION |")
	assert.Empty(t, got.rpc.Unused())
}

// An executed call: measure, then sign and submit the call and poll until it is applied.
func TestRecordedRun_ExecutedCall(t *testing.T) {
	// The key the recording was made with. It is derived here, as in TestReportGolden, not stored.
	var raw [32]byte
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	kp, err := keypair.FromRawSeed(raw)
	require.NoError(t, err)
	t.Setenv(secretKeyEnv, kp.Seed())

	got := runRecorded(t, "execute-transfer",
		"--baseline", filepath.Join("testdata", "golden_input_empty.json"),
		"--fixture", filepath.Join("testdata", "golden_fixture_execute.json"),
		"--execute")

	assert.Equal(t, exitOK, got.code, got.stderr)
	assert.Contains(t, got.stdout, "RAN: SUCCESS")
	assert.Contains(t, got.stdout, "| transfer | CPUInstructions | n/a")
	assert.Empty(t, got.rpc.Unused())
	assert.NotContains(t, got.stdout+got.stderr, kp.Seed())
	assert.Contains(t, strings.Join(got.rpc.Requests(), "\n"), "sendTransaction")
}

// A request the recording does not hold fails the test and the run, instead of being answered with
// something invented. The test helper's own failure is caught with a stand-in for *testing.T.
func TestRecordedRun_UnrecordedRequestIsRefused(t *testing.T) {
	tb := &failureRecorder{}
	srv := recordedrpc.LoadServer(tb, filepath.Join("testdata", "recorded", "measure-fixture.json"))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	// This fixture is not the recorded one, so its simulation was never recorded.
	code := run(context.Background(), []string{
		"--baseline", filepath.Join("testdata", "snapshot_testnet.json"),
		"--fixture", filepath.Join("testdata", "golden_fixture_execute.json"),
		"--rpc-url", srv.URL, "--ascii",
	}, strings.NewReader(""), &stdout, &stderr)

	assert.Equal(t, exitError, code)
	require.NotEmpty(t, tb.errors, "the unrecorded request must be reported to the test")
	assert.Contains(t, tb.errors[0], "request not recorded")
	assert.Empty(t, stdout.String(), "no report is printed for a run that could not be measured")
}

// failureRecorder collects failures that the recorded server reports, in place of failing the test.
type failureRecorder struct {
	errors   []string
	cleanups []func()
}

func (f *failureRecorder) Helper() {}
func (f *failureRecorder) Errorf(format string, args ...any) {
	f.errors = append(f.errors, fmt.Sprintf(format, args...))
}
func (f *failureRecorder) Cleanup(fn func()) { f.cleanups = append(f.cleanups, fn) }

// Every recording says where and when it was made, and the files the tests rely on exist.
func TestRecordings_AreDocumented(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "recorded", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)
	readme, err := os.ReadFile(filepath.Join("testdata", "README.md"))
	require.NoError(t, err)
	for _, f := range files {
		rec, err := recordedrpc.Load(f)
		require.NoError(t, err)
		assert.Equal(t, "Test SDF Network ; September 2015", rec.Network, f)
		assert.Contains(t, string(readme), filepath.Base(f), "testdata/README.md must describe %s", f)
	}
}

// The recorded server and the recorder are reachable from tests only: no package the released
// binary is built from imports them, so core cannot answer a measurement from recorded data.
func TestBinaryDoesNotLinkRecordedRPC(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go tool")
	}
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	require.NoError(t, err, string(out))
	assert.NotContains(t, string(out), "soroban-budget-core/internal/recordedrpc")
}
