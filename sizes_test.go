package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventsAndReturnSize_Captured(t *testing.T) {
	tests := []struct {
		name string
		file string
		want int64
	}{
		// 188-byte successful contract event + 4-byte void return value; the two diagnostic
		// events do not count.
		{name: "contract event and void return", file: "simulate_transfer_to_contract.json", want: 192},
		// No contract event (only diagnostic ones); 20-byte i128 return value.
		{name: "diagnostic events only", file: "simulate_balance_check.json", want: 20},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sim SimulateTransactionResponse
			require.NoError(t, json.Unmarshal(capturedFile(t, tt.file), &sim))
			got, err := eventsAndReturnSize(&sim)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestEventsAndReturnSize_Edges(t *testing.T) {
	t.Run("response without events or results reports zero", func(t *testing.T) {
		got, err := eventsAndReturnSize(&SimulateTransactionResponse{})
		require.NoError(t, err)
		assert.Zero(t, got)
	})

	t.Run("failed call event does not count", func(t *testing.T) {
		ev := xdr.DiagnosticEvent{InSuccessfulContractCall: false, Event: xdr.ContractEvent{
			Type: xdr.ContractEventTypeContract,
			Body: xdr.ContractEventBody{V: 0, V0: &xdr.ContractEventV0{Topics: []xdr.ScVal{}, Data: xdr.ScVal{Type: xdr.ScValTypeScvVoid}}},
		}}
		raw, err := xdr.MarshalBase64(ev)
		require.NoError(t, err)
		var sim SimulateTransactionResponse
		sim.Result.Events = []string{raw}
		got, err := eventsAndReturnSize(&sim)
		require.NoError(t, err)
		assert.Zero(t, got)
	})

	t.Run("undecodable event is an error, not zero", func(t *testing.T) {
		var sim SimulateTransactionResponse
		sim.Result.Events = []string{"AAAA"}
		_, err := eventsAndReturnSize(&sim)
		assert.ErrorContains(t, err, "failed to decode an event XDR")
	})

	t.Run("undecodable return value is an error", func(t *testing.T) {
		var sim SimulateTransactionResponse
		sim.Result.Results = []struct {
			Auth []string `json:"auth"`
			XDR  string   `json:"xdr"`
		}{{XDR: "AAAA"}}
		_, err := eventsAndReturnSize(&sim)
		assert.ErrorContains(t, err, "failed to decode the return value XDR")
	})
}

func TestTxSizeBytes(t *testing.T) {
	var sim SimulateTransactionResponse
	require.NoError(t, json.Unmarshal(capturedFile(t, "simulate_balance_check.json"), &sim))

	tx := validFixtureXDR(t)
	size, ok, err := txSizeBytes(tx, &sim)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Greater(t, size, int64(len(tx))*3/4, "the built envelope carries the simulation data")
	assert.LessOrEqual(t, size, testnetCaps()[metricTxSize])

	t.Run("fixture that is not a v1 envelope is unavailable, not invented", func(t *testing.T) {
		_, ok, err := txSizeBytes("AAAA", &sim)
		require.NoError(t, err)
		assert.False(t, ok)
	})

	t.Run("undecodable transactionData is an error", func(t *testing.T) {
		bad := sim
		bad.Result.TransactionData = "AAAA"
		_, _, err := txSizeBytes(tx, &bad)
		assert.ErrorContains(t, err, "failed to decode transactionData XDR")
	})
}

func TestFormatCallSizes(t *testing.T) {
	caps := NetworkCaps{ProtocolVersion: 29, Ledger: 100, Limits: testnetCaps()}
	calls := []measuredCall{
		{Name: "ok", TxSize: 276, TxSizeKnown: true, EventsSize: 192},
		{Name: "big", TxSize: 130_000, TxSizeKnown: true, EventsSize: 16_000},
		{Name: "unknown", EventsSize: 0},
	}
	out, warns := FormatCallSizes(calls, caps, 80)
	assert.Contains(t, out, "### Transaction size (simulated)")
	assert.Contains(t, out, "### Events and return value size (simulated)")
	assert.Contains(t, out, "| ok | 276 | 0.21% | ✅ OK |")
	assert.Contains(t, out, "| ok | 192 | 1.17% | ✅ OK |")
	assert.Contains(t, out, "| big | 130000 | 98.41% | ⚠️ CAP WARNING |")
	assert.Contains(t, out, "| big | 16000 | 97.66% | ⚠️ CAP WARNING |")
	assert.Contains(t, out, "| unknown | n/a | n/a | — |")
	assert.Len(t, warns, 2)
	assert.Contains(t, warns[0], "big")

	t.Run("cap warning threshold off flags nothing", func(t *testing.T) {
		_, warns := FormatCallSizes(calls, caps, 0)
		assert.Empty(t, warns)
	})
}

func TestRun_SizeSections(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	require.NoError(t, os.WriteFile(base, []byte(`{"schema_version":"2.0","functions":[]}`), 0o644))
	rpc, _ := callRPC(t)

	t.Run("fixture run shows both sections from captured responses", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--fixture", filepath.Join("testdata", "fixture.json"), "--only", "transfer_to_contract", "--rpc-url", rpc.URL}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitOK, code, stderr.String())
		out := stdout.String()
		assert.Contains(t, out, "### Transaction size (simulated)")
		assert.Contains(t, out, "tx_max_size_bytes limit (132,096 bytes")
		assert.Contains(t, out, "| transfer_to_contract |")
		assert.Contains(t, out, "### Events and return value size (simulated)")
		assert.Contains(t, out, "| transfer_to_contract | 192 |")
	})

	t.Run("a call over the cap warning level fails with --fail-on-cap-warning", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--baseline", base, "--fixture", filepath.Join("testdata", "fixture.json"), "--only", "transfer_to_contract", "--rpc-url", rpc.URL, "--cap-warning-pct", "0.01", "--fail-on-cap-warning"}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitRegression, code)
		assert.Contains(t, stdout.String(), "⚠️ CAP WARNING |")
		assert.Contains(t, stderr.String(), "cap warning(s) and --fail-on-cap-warning is set")
	})
}
